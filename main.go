// popup renders one interactive pop-up, prints the answer, and exits.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Version is the user-visible release marker, bumped manually.
const Version = "0.4.0"

// Exit codes. A signal exits with 128 plus its number, as shells report it.
const (
	exitSubmitted = 0
	exitDismissed = 1
	exitError     = 2
)

const usage = `popup — render one interactive pop-up, print the answer, exit.

Usage:
  popup [flags]

Content (at least one is required):
  --title TEXT          set into the top border
  --banner TEXT         headline
  --body TEXT           main text
  --footer TEXT         closing line, dim

Inputs (repeatable, shown in the order given):
  --text LABEL          one-line text field
  --choice LABEL        pick one of the --option values that follow it
  --option TEXT         an option for the preceding --choice
  --confirm LABEL       yes or no; starts on no

Behavior:
  --dismiss KEYS        what dismisses a pop-up without inputs: any (default),
                        or esc for only esc and ctrl+c

Appearance:
  --border BORDER       rounded (default), square, thick, double or none, plus
                        optional style words: "double red". With none, the
                        text fills the pane from the top left.
  --fill                stretch the border to the whole pane, with the footer
                        on its last row, instead of centering a box sized to
                        its content; no effect with --border none
  --banner-style STYLE  default "bold"
  --banner-fill         extend the banner's background to the full text width,
                        as a bar: --banner-fill --banner-style "white on red"
  --input-style STYLE   prompts and the selected option; default "cyan"

  STYLE is a list of words: bold dim italic underline strike reverse, a
  color, and "on COLOR" for the background. A COLOR is black red green yellow
  blue magenta cyan white gray, bright-<name>, 0-255, #rgb or #rrggbb.
  Example: "bold yellow on #202020".

Links: [label](scheme:target) in the banner, body or footer becomes an OSC 8
hyperlink. Any scheme works. Write \[ for a literal bracket.

Keys:
  no inputs    any key dismisses, or only esc and ctrl+c with --dismiss esc
  inputs       enter accepts and moves on, submitting after the last;
               tab/shift+tab move between inputs; arrows (or j/k, h/l) select;
               y/n answer a confirm; esc or ctrl+c dismisses

Output: one line per input on stdout, in order: the text, the chosen option,
or yes/no. The pop-up itself is drawn on /dev/tty.

Exit codes:
  0    submitted ("no" is an answer too, so it also exits 0)
  1    dismissed; nothing on stdout
  2    error, with a message on stderr
  129  closed by SIGHUP
  130  closed by SIGINT
  143  closed by SIGTERM

Other flags: --help, --version
`

type config struct {
	title, banner, body, footer string
	border                      border
	fill, bannerFill            bool
	escOnly                     bool
	bannerStyle, inputStyle     lipgloss.Style
	inputs                      []*input
}

var errVersion = errors.New("version requested")

func parseArgs(args []string) (config, error) {
	c := config{}
	borderSpec, bannerSpec, inputSpec := "rounded", "bold", "cyan"

	fs := flag.NewFlagSet("popup", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&c.title, "title", "", "")
	fs.StringVar(&c.banner, "banner", "", "")
	fs.StringVar(&c.body, "body", "", "")
	fs.StringVar(&c.footer, "footer", "", "")
	fs.StringVar(&borderSpec, "border", borderSpec, "")
	fs.StringVar(&bannerSpec, "banner-style", bannerSpec, "")
	fs.StringVar(&inputSpec, "input-style", inputSpec, "")
	fs.Func("dismiss", "", func(s string) error {
		if s != "any" && s != "esc" {
			return errors.New("must be any or esc")
		}
		c.escOnly = s == "esc"
		return nil
	})
	fs.BoolVar(&c.bannerFill, "banner-fill", false, "")
	fs.BoolVar(&c.fill, "fill", false, "")
	version := fs.Bool("version", false, "")

	add := func(k kind) func(string) error {
		return func(label string) error {
			c.inputs = append(c.inputs, newInput(k, label))
			return nil
		}
	}
	fs.Func("text", "", add(kindText))
	fs.Func("choice", "", add(kindChoice))
	fs.Func("confirm", "", add(kindConfirm))
	fs.Func("option", "", func(s string) error {
		if len(c.inputs) == 0 || c.inputs[len(c.inputs)-1].kind != kindChoice {
			return errors.New("--option must follow a --choice")
		}
		// Options are echoed verbatim as one output line, so reject what
		// could not be shown or would split the line.
		if s == "" || clean(s) != s || strings.Contains(s, "\n") {
			return errors.New("an option must be non-empty, without control characters")
		}
		in := c.inputs[len(c.inputs)-1]
		in.options = append(in.options, s)
		return nil
	})

	if err := fs.Parse(args); err != nil {
		return c, err
	}
	if *version {
		return c, errVersion
	}
	if fs.NArg() > 0 {
		return c, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	for _, in := range c.inputs {
		if in.kind == kindChoice && len(in.options) == 0 {
			return c, fmt.Errorf("--choice %q has no --option", in.label)
		}
	}
	if c.title+c.banner+c.body+c.footer == "" && len(c.inputs) == 0 {
		return c, errors.New("nothing to show")
	}

	var err error
	if c.border, err = parseBorder(borderSpec); err != nil {
		return c, fmt.Errorf("--border: %w", err)
	}
	if c.bannerStyle, err = parseStyle(bannerSpec); err != nil {
		return c, fmt.Errorf("--banner-style: %w", err)
	}
	if c.inputStyle, err = parseStyle(inputSpec); err != nil {
		return c, fmt.Errorf("--input-style: %w", err)
	}
	return c, nil
}

// screen is the terminal as Bubble Tea writes to it, minus "erase below".
// After a shrink, Bubble Tea sends that with the cursor still on the last cell
// it drew, which wipes the corner of a border that reaches the edge. The view
// always covers every row, so there is never anything below to erase.
type screen struct{ *os.File }

func (s screen) Write(p []byte) (int, error) {
	if _, err := s.File.Write(bytes.ReplaceAll(p, []byte(ansi.EraseScreenBelow), nil)); err != nil {
		return 0, err
	}
	return len(p), nil
}

func main() { os.Exit(run(os.Args[1:])) }

func run(args []string) int {
	fail := func(err error) int {
		fmt.Fprintf(os.Stderr, "popup: %v\n", err)
		return exitError
	}

	// Caught from the start, so a signal during startup is not lost.
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM)

	// Styles take their color support from the default renderer, which must
	// describe the terminal rather than a captured stdout.
	tty, ttyErr := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if ttyErr == nil {
		defer tty.Close()
		lipgloss.SetDefaultRenderer(lipgloss.NewRenderer(tty))
	}

	c, err := parseArgs(args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		fmt.Print(usage)
		return 0
	case errors.Is(err, errVersion):
		fmt.Println(Version)
		return 0
	case err != nil:
		return fail(fmt.Errorf("%w (see popup --help)", err))
	case ttyErr != nil:
		return fail(fmt.Errorf("needs a terminal: %w", ttyErr))
	}

	// Mouse reporting stays off so the terminal keeps handling link clicks.
	p := tea.NewProgram(newModel(c),
		tea.WithInput(tty), tea.WithOutput(screen{tty}),
		tea.WithAltScreen(), tea.WithoutSignalHandler())
	go func() { p.Send(<-sigs) }()

	final, err := p.Run()
	m, _ := final.(model)
	if m.signal != 0 {
		return 128 + int(m.signal)
	}
	if err != nil {
		return fail(err)
	}
	if !m.submitted {
		return exitDismissed
	}
	for _, in := range m.inputs {
		if _, err := fmt.Println(in.answer()); err != nil {
			return fail(err)
		}
	}
	return exitSubmitted
}
