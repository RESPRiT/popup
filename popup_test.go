package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

func mustModel(t *testing.T, args ...string) model {
	t.Helper()
	c, err := parseArgs(args)
	if err != nil {
		t.Fatalf("parseArgs(%q): %v", args, err)
	}
	return newModel(c)
}

// press sends keys: names such as "enter", or else typed text.
func press(t *testing.T, m model, keys ...string) (model, bool) {
	t.Helper()
	named := map[string]tea.KeyType{
		"enter": tea.KeyEnter, "esc": tea.KeyEsc, "ctrl+c": tea.KeyCtrlC,
		"tab": tea.KeyTab, "shift+tab": tea.KeyShiftTab, "up": tea.KeyUp, "down": tea.KeyDown,
	}
	quit := false
	for _, k := range keys {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		if typ, ok := named[k]; ok {
			msg = tea.KeyMsg{Type: typ}
		}
		next, cmd := m.Update(msg)
		m = next.(model)
		if cmd != nil {
			_, quit = cmd().(tea.QuitMsg)
		}
	}
	return m, quit
}

func resize(m model, w, h int) model {
	next, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return next.(model)
}

func TestParseArgsErrors(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"--nope"},
		{"--body", "x", "extra"},
		{"--choice", "x"},
		{"--option", "x"},
		{"--text", "a", "--option", "x"},
		{"--choice", "a", "--option", "x\ny"},
		{"--choice", "a", "--option", ""},
		{"--body", "x", "--banner-style", "wat"},
		{"--body", "x", "--input-style", "on"},
		{"--body", "x", "--border", "wavy"},
		{"--body", "x", "--dismiss", "enter"},
	} {
		if _, err := parseArgs(args); err == nil {
			t.Errorf("parseArgs(%q) succeeded", args)
		}
	}
}

func TestParseStyle(t *testing.T) {
	st, err := parseStyle("Bold bright-yellow on #202020")
	if err != nil {
		t.Fatal(err)
	}
	if !st.GetBold() || st.GetForeground() != lipgloss.Color("11") || st.GetBackground() != lipgloss.Color("#202020") {
		t.Errorf("wrong style: %v %v %v", st.GetBold(), st.GetForeground(), st.GetBackground())
	}
}

func TestAnyKeyDismissesWithoutInputs(t *testing.T) {
	for _, k := range []string{"x", "enter", "esc", "ctrl+c", "up"} {
		m, quit := press(t, mustModel(t, "--body", "hi"), k)
		if !quit || m.submitted {
			t.Errorf("%s: quit=%v submitted=%v", k, quit, m.submitted)
		}
	}
}

func TestDismissEsc(t *testing.T) {
	m := mustModel(t, "--body", "hi", "--dismiss", "esc")
	for _, msg := range []tea.KeyMsg{
		{Type: tea.KeyRunes, Runes: []rune("x")},
		{Type: tea.KeyRunes, Runes: []rune("x"), Alt: true},
		{Type: tea.KeyRunes, Runes: []rune("esc"), Paste: true},
		{Type: tea.KeyRunes, Runes: []rune("\x1b"), Paste: true},
		{Type: tea.KeyEnter}, {Type: tea.KeySpace}, {Type: tea.KeyUp}, {Type: tea.KeyTab},
	} {
		if _, cmd := m.Update(msg); cmd != nil {
			t.Errorf("%q dismissed", msg)
		}
	}
	for _, msg := range []tea.KeyMsg{{Type: tea.KeyEsc}, {Type: tea.KeyEsc, Alt: true}, {Type: tea.KeyCtrlC}} {
		next, cmd := m.Update(msg)
		if cmd == nil || next.(model).submitted {
			t.Errorf("%q did not dismiss", msg)
		}
	}
}

func TestInputs(t *testing.T) {
	args := []string{"--text", "Name", "--choice", "Env", "--option", "dev", "--option", "prod", "--confirm", "Sure?"}
	for _, tc := range []struct {
		keys      []string
		submitted bool
		want      []string
	}{
		{[]string{"ann", "enter", "down", "enter", "y"}, true, []string{"ann", "prod", "yes"}},
		{[]string{"enter", "enter", "enter"}, true, []string{"", "dev", "no"}},
		{[]string{"tab", "down", "down", "up", "shift+tab", "jk", "enter", "enter", "n"}, true, []string{"jk", "dev", "no"}},
		{[]string{"ann", "enter", "esc"}, false, nil},
		{[]string{"ctrl+c"}, false, nil},
	} {
		m, quit := press(t, mustModel(t, args...), tc.keys...)
		if !quit || m.submitted != tc.submitted {
			t.Errorf("%v: quit=%v submitted=%v", tc.keys, quit, m.submitted)
		}
		if !tc.submitted {
			continue
		}
		var got []string
		for _, in := range m.inputs {
			got = append(got, in.answer())
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%v: got %q, want %q", tc.keys, got, tc.want)
		}
	}
}

func TestSignalQuits(t *testing.T) {
	next, cmd := mustModel(t, "--text", "x").Update(syscall.SIGTERM)
	if next.(model).signal != syscall.SIGTERM || cmd == nil {
		t.Error("signal did not quit")
	}
}

func TestWrap(t *testing.T) {
	for _, tc := range []struct {
		in    string
		width int
		want  []string
	}{
		{"one two three", 8, []string{"one two", "three"}},
		{"a   b", 10, []string{"a   b"}},
		{"abcdefgh", 3, []string{"abc", "def", "gh"}},
		{"abc def", 3, []string{"abc", "def"}},
		{"a\n\nb", 5, []string{"a", "", "b"}},
		{"日本語", 4, []string{"日本", "語"}},
		{"日", 1, []string{"日"}},
	} {
		if got := wrapPlain(tc.in, tc.width); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("wrap(%q, %d) = %q, want %q", tc.in, tc.width, got, tc.want)
		}
	}
}

func TestLinks(t *testing.T) {
	plain := lipgloss.NewStyle()
	open := "\x1b]8;id=popup1;ssh://host\x1b\\"
	end := "\x1b]8;;\x1b\\"

	got := renderText("[Open it](ssh://host) now", plain, 40)
	if len(got) != 1 || !strings.HasPrefix(got[0], open) || strings.Count(got[0], end) != 1 ||
		ansi.Strip(got[0]) != "Open it now" {
		t.Errorf("link: %q", got)
	}
	// A wrapped link is closed and reopened, with the same id, on each line.
	got = renderText("[Open it](ssh://host)", plain, 4)
	if len(got) != 2 {
		t.Fatalf("wrapped link: %q", got)
	}
	for _, l := range got {
		if !strings.HasPrefix(l, open) || !strings.HasSuffix(l, end) {
			t.Errorf("wrapped link line: %q", l)
		}
	}
	for in, want := range map[string]string{
		`\[a](b:c)`:      "[a](b:c)",
		"[a](no-scheme)": "[a](no-scheme)",
		"[x] done":       "[x] done",
	} {
		if got := renderText(in, plain, 40); got[0] != want {
			t.Errorf("%q rendered as %q", in, got[0])
		}
	}
}

func TestControlCharactersAreDropped(t *testing.T) {
	m := resize(mustModel(t, "--title", "a\x1b[31m", "--body", "b\x1b]0;x\x07 [l](x:\x1b\\y)", "--text", "c\x1b[2J"), 60, 12)
	for _, bad := range []string{"\x1b[31m", "\x1b]0;", "\x1b[2J", "\x07"} {
		if strings.Contains(m.View(), bad) {
			t.Errorf("view contains %q", bad)
		}
	}
}

func TestFill(t *testing.T) {
	const banner, body, footer = "Waiting on a prompt", "Open it", "Press any key"
	m := mustModel(t, "--fill", "--title", "T", "--banner", banner, "--body", body, "--footer", footer)
	for w := 24; w <= 90; w++ {
		for h := 5; h <= 40; h++ {
			m = resize(m, w, h)
			lines := strings.Split(ansi.Strip(m.View()), "\n")
			if len(lines) != h {
				t.Fatalf("%dx%d: %d lines", w, h, len(lines))
			}
			for _, l := range lines {
				if ansi.StringWidth(l) != w {
					t.Fatalf("%dx%d: line is not full width: %q", w, h, l)
				}
			}
			if !strings.HasPrefix(lines[1], "│ "+banner) || !strings.HasPrefix(lines[h-2], "│ "+footer) ||
				!strings.Contains(strings.Join(lines[2:h-2], ""), body) {
				t.Fatalf("%dx%d: misplaced content:\n%s", w, h, strings.Join(lines, "\n"))
			}
		}
	}
	// Without a footer the border still reaches the bottom.
	m = resize(mustModel(t, "--fill", "--body", "x"), 30, 9)
	if n := len(strings.Split(m.View(), "\n")); n != 9 {
		t.Errorf("no footer: %d lines", n)
	}
	// Borderless pop-ups are unaffected.
	none := []string{"--border", "none", "--body", "x", "--footer", "y"}
	if resize(mustModel(t, none...), 30, 9).View() != resize(mustModel(t, append(none, "--fill")...), 30, 9).View() {
		t.Error("--fill changed a borderless pop-up")
	}
}

func TestScreenDropsEraseBelow(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	in := "╯" + ansi.EraseScreenBelow + ansi.CursorPosition(0, 7)
	if n, err := (screen{f}).Write([]byte(in)); n != len(in) || err != nil {
		t.Fatalf("Write = %d, %v", n, err)
	}
	got, _ := os.ReadFile(f.Name())
	if want := "╯" + ansi.CursorPosition(0, 7); string(got) != want {
		t.Errorf("wrote %q, want %q", got, want)
	}
}

func TestBannerFill(t *testing.T) {
	r := lipgloss.DefaultRenderer()
	old := r.ColorProfile()
	r.SetColorProfile(termenv.ANSI)
	defer r.SetColorProfile(old)

	// barWidth is how many columns of a line have a red background.
	barWidth := func(line string) int {
		n := 0
		for _, part := range strings.Split(line, "\x1b[")[1:] {
			sgr, text, ok := strings.Cut(part, "m")
			if ok && slices.Contains(strings.Split(sgr, ";"), "41") {
				n += ansi.StringWidth(text)
			}
		}
		return n
	}
	bars := func(m model) (out []int) {
		for _, l := range strings.Split(m.View(), "\n") {
			if n := barWidth(l); n > 0 {
				out = append(out, n)
			}
		}
		return out
	}
	args := func(banner string, more ...string) []string {
		return append([]string{"--banner", banner, "--banner-style", "bold white on red", "--body", "x", "--footer", "a longer footer line"}, more...)
	}

	for _, more := range [][]string{{"--fill"}, {"--border", "none"}} {
		m := mustModel(t, args(" ⚠  Prompt", append(more, "--banner-fill")...)...)
		for _, size := range [][2]int{{80, 24}, {56, 7}, {30, 7}, {64, 11}} {
			m = resize(m, size[0], size[1])
			if got, want := bars(m), []int{size[0] - 4}; !reflect.DeepEqual(got, want) {
				t.Errorf("%v %v: bars %v, want %v", more, size, got, want)
			}
			if !strings.Contains(ansi.Strip(m.View()), "  ⚠  Prompt") {
				t.Errorf("%v %v: leading space lost", more, size)
			}
		}
	}

	// Every line of a wrapped banner, also when it is cut short.
	long := strings.Repeat("wrapped banner ", 6)
	m := resize(mustModel(t, args(long, "--fill", "--banner-fill")...), 34, 12)
	if got := bars(m); len(got) < 3 || slices.Min(got) != 30 {
		t.Errorf("wrapped: bars %v", got)
	}
	m = resize(m, 34, 6)
	if got := bars(m); len(got) != 2 || slices.Min(got) != 30 {
		t.Errorf("cut short: bars %v\n%s", got, m.View())
	}

	// A centered box keeps its size; without the flag nothing is padded.
	m = resize(mustModel(t, args("hi", "--banner-fill")...), 80, 24)
	if got := bars(m); !reflect.DeepEqual(got, []int{len("a longer footer line")}) {
		t.Errorf("centered: bars %v", got)
	}
	m = resize(mustModel(t, args("hi", "--fill")...), 80, 24)
	if got := bars(m); !reflect.DeepEqual(got, []int{2}) {
		t.Errorf("without the flag: bars %v", got)
	}
}

// Whatever the pane size, the view covers it exactly, and the focused line is shown.
func TestViewFits(t *testing.T) {
	long := strings.Repeat("some long text 日本語 ", 8)
	inputs := []string{"--text", "Name", "--choice", "Pick " + long, "--confirm", "Sure?"}
	var options []string
	for i := range 12 {
		options = append(options, "--option", fmt.Sprintf("o%d", i))
	}
	inputs = append(inputs[:4:4], append(options, inputs[4:]...)...)
	for _, border := range []string{"rounded", "none", "fill"} {
		text := []string{"--border", strings.Replace(border, "fill", "rounded", 1), "--banner-fill", "--fill=" + strconv.FormatBool(border == "fill"), "--title", long, "--banner", long, "--body", "[" + long + "](x:y)\n" + long, "--footer", long}
		for _, args := range [][]string{text, append(text, inputs...)} {
			m := mustModel(t, args...)
			if len(m.inputs) > 0 {
				m, _ = press(t, m, "tab", "down", "down", "down", "down", "down", "down")
			}
			for w := 2; w <= 90; w++ {
				for h := 1; h <= 40; h++ {
					m = resize(m, w, h)
					lines := strings.Split(m.View(), "\n")
					if len(lines) != h {
						t.Fatalf("%s %dx%d: %d lines", border, w, h, len(lines))
					}
					for _, l := range lines {
						if ansi.StringWidth(l) > w {
							t.Fatalf("%s %dx%d: line too wide: %q", border, w, h, l)
						}
					}
					if len(m.inputs) > 0 && w >= 12 && !strings.Contains(m.View(), "> o6") {
						t.Fatalf("%s %dx%d: selected option hidden:\n%s", border, w, h, m.View())
					}
				}
			}
		}
	}
}
