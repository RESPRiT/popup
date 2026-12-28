package main

import (
	"slices"
	"strings"
	"syscall"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

type kind int

const (
	kindText kind = iota
	kindChoice
	kindConfirm
)

// fieldWidth is the preferred width of a text field, prompt included.
const fieldWidth = 40

type input struct {
	kind    kind
	label   string
	options []string
	cursor  int
	field   textinput.Model
}

func newInput(k kind, label string) *input {
	in := &input{kind: k, label: label}
	switch k {
	case kindText:
		in.field = textinput.New()
		in.field.Cursor.SetMode(cursor.CursorStatic)
	case kindConfirm:
		// Starts on "no", so a stray enter agrees to nothing.
		in.options, in.cursor = []string{"yes", "no"}, 1
	}
	return in
}

func (in *input) answer() string {
	if in.kind == kindText {
		return in.field.Value()
	}
	return in.options[in.cursor]
}

// lines renders the input, and reports which line must stay visible.
func (in *input) lines(width int, focused bool, st lipgloss.Style) (out []string, focus int) {
	dim := lipgloss.NewStyle().Faint(true)
	label := lipgloss.NewStyle()
	if !focused {
		label, st = dim, dim
	}
	for _, l := range wrapPlain(in.label, width) {
		out = append(out, label.Render(l))
	}
	focus = len(out)

	switch in.kind {
	case kindText:
		in.field.PromptStyle = st
		out = append(out, ansi.Truncate(in.field.View(), width, ""))
	case kindChoice:
		focus += in.cursor
		for i, o := range in.options {
			if i == in.cursor {
				out = append(out, st.Render(ansi.Truncate("> "+o, width, "…")))
			} else {
				out = append(out, ansi.Truncate("  "+o, width, "…"))
			}
		}
	case kindConfirm:
		cells := []string{" Yes ", " No "}
		cells[in.cursor] = st.Render([]string{"[Yes]", "[No]"}[in.cursor])
		out = append(out, ansi.Truncate(cells[0]+" "+cells[1], width, ""))
	}
	return out, focus
}

func wrapPlain(s string, width int) []string {
	if s == "" {
		return nil
	}
	var out []string
	for _, line := range wrap(appendCells(nil, clean(s), "", 0), width) {
		var b strings.Builder
		for _, c := range line {
			b.WriteString(c.text)
		}
		out = append(out, b.String())
	}
	return out
}

type model struct {
	config
	focus         int
	width, height int
	submitted     bool
	signal        syscall.Signal
}

func newModel(c config) model {
	m := model{config: c}
	m.setFocus(0)
	return m
}

func (m *model) setFocus(i int) {
	m.focus = i
	for j, in := range m.inputs {
		if in.kind != kindText {
			continue
		}
		if j == i {
			in.field.Focus()
		} else {
			in.field.Blur()
		}
	}
}

func (m model) Init() tea.Cmd { return nil }

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case syscall.Signal:
		m.signal = msg
		return m, tea.Quit
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		if m.width <= 0 || m.height <= 0 { // a terminal that reports no size
			m.width, m.height = 80, 24
		}
		inner, _, _ := m.inner()
		for _, in := range m.inputs {
			if in.kind == kindText {
				// Leaves room for the two-column prompt and the cursor.
				in.field.Width = max(1, min(inner, fieldWidth)-3)
				in.field.SetCursor(in.field.Position())
			}
		}
	case tea.KeyMsg:
		return m.key(msg)
	}
	return m, nil
}

func (m model) key(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// By type, because a quick double esc arrives as alt+esc.
	if msg.Type == tea.KeyEsc || msg.Type == tea.KeyCtrlC {
		return m, tea.Quit
	}
	if len(m.inputs) == 0 {
		if msg.Paste || m.escOnly {
			return m, nil
		}
		return m, tea.Quit
	}
	in, k := m.inputs[m.focus], msg.String()
	switch k {
	case "enter":
		return m.accept()
	case "tab":
		m.setFocus((m.focus + 1) % len(m.inputs))
		return m, nil
	case "shift+tab":
		m.setFocus((m.focus + len(m.inputs) - 1) % len(m.inputs))
		return m, nil
	}
	if in.kind == kindText {
		var cmd tea.Cmd
		in.field, cmd = in.field.Update(msg)
		return m, cmd
	}
	switch k {
	case "up", "k", "left", "h":
		in.cursor = max(0, in.cursor-1)
	case "down", "j", "right", "l":
		in.cursor = min(len(in.options)-1, in.cursor+1)
	case "y", "Y", "n", "N":
		if in.kind == kindConfirm {
			in.cursor = strings.Index("yn", strings.ToLower(k))
			return m.accept()
		}
	}
	return m, nil
}

func (m model) accept() (tea.Model, tea.Cmd) {
	if m.focus < len(m.inputs)-1 {
		m.setFocus(m.focus + 1)
		return m, nil
	}
	m.submitted = true
	return m, tea.Quit
}

// inner returns the space for content, and whether a border is drawn. Panes
// too small to hold a border go without one.
func (m model) inner() (width, height int, bordered bool) {
	if !m.border.none && m.width >= 8 && m.height >= 3 {
		return m.width - 4, m.height - 2, true
	}
	if m.width >= 8 {
		return m.width - 4, m.height, false
	}
	return m.width, m.height, false
}

// section is a block of lines. When rows run out, a section with a focus line
// scrolls to keep it visible; the others are cut short.
type section struct {
	lines  []string
	focus  int
	scroll bool
	rank   int  // lower is kept longer
	bottom bool // sits on the last row of a filled border
	bar    bool // is padded to the full width in the banner style
	rows   int
}

func (m model) sections(width int, bordered bool) []*section {
	var out []*section
	add := func(rank int, lines []string) {
		if len(lines) > 0 {
			out = append(out, &section{lines: lines, rank: rank})
		}
	}
	if !bordered && m.title != "" {
		add(4, []string{lipgloss.NewStyle().Bold(true).Render(ansi.Truncate(oneLine(m.title), width, "…"))})
	}
	if m.banner != "" {
		add(1, renderText(m.banner, m.bannerStyle, width))
		out[len(out)-1].bar = m.bannerFill
	}
	add(3, renderText(m.body, lipgloss.NewStyle(), width))
	if len(m.inputs) > 0 {
		s := &section{scroll: true}
		for i, in := range m.inputs {
			lines, focus := in.lines(width, i == m.focus, m.inputStyle)
			if i == m.focus {
				s.focus = len(s.lines) + focus
			}
			s.lines = append(s.lines, lines...)
		}
		out = append(out, s)
	}
	if m.footer != "" {
		add(2, renderText(m.footer, lipgloss.NewStyle().Faint(true), width))
		out[len(out)-1].bottom = true
	}
	return out
}

// allot shares the rows out: one to each section first, then the rest, both
// in order of rank. It returns the rows left over.
func allot(sections []*section, rows int) int {
	ranked := slices.Clone(sections)
	slices.SortStableFunc(ranked, func(a, b *section) int { return a.rank - b.rank })
	for _, s := range ranked {
		s.rows = min(1, rows)
		rows -= s.rows
	}
	for _, s := range ranked {
		extra := min(len(s.lines)-s.rows, rows)
		s.rows += extra
		rows -= extra
	}
	return rows
}

func (s *section) visible(width int) []string {
	if s.rows >= len(s.lines) || s.rows == 0 {
		return s.lines[:s.rows]
	}
	if !s.scroll {
		out := slices.Clone(s.lines[:s.rows])
		out[s.rows-1] = ansi.Truncate(out[s.rows-1], width-1, "") + "…"
		return out
	}
	start := min(max(0, s.focus-s.rows/2), len(s.lines)-s.rows)
	out := slices.Clone(s.lines[start : start+s.rows])
	if start > 0 {
		out[0] = ansi.Truncate(out[0], width-2, "") + " ↑"
	}
	if start+s.rows < len(s.lines) {
		last := s.rows - 1
		out[last] = ansi.Truncate(out[last], width-2, "") + " ↓"
	}
	return out
}

func (m model) View() string {
	if m.width == 0 {
		return ""
	}
	width, height, bordered := m.inner()
	sections := m.sections(width, bordered)
	spare := allot(sections, height)

	// Blank lines between sections, only if all of them fit.
	gap := spare >= len(sections)-1
	if gap {
		spare -= len(sections) - 1
	}
	fill := m.fill && bordered
	content := 0
	for _, s := range sections {
		// Measured over every line, so scrolling does not resize the box.
		for _, l := range s.lines {
			w := ansi.StringWidth(l)
			if s.rows < len(s.lines) {
				w += 2
			}
			content = max(content, w)
		}
	}
	title := oneLine(m.title)
	if bordered && !fill {
		content = min(width, max(content, ansi.StringWidth(title)+2))
	} else {
		content = width
	}

	var lines []string
	for i, s := range sections {
		if gap && i > 0 {
			lines = append(lines, "")
		}
		if fill && s.bottom {
			lines = append(lines, make([]string, spare)...)
			spare = 0
		}
		visible := s.visible(width)
		if s.bar {
			visible = m.bar(visible, content)
		}
		lines = append(lines, visible...)
	}

	if !bordered {
		if spare > 0 {
			lines = append([]string{""}, lines...)
		}
		if width < m.width {
			for i := range lines {
				lines[i] = "  " + lines[i]
			}
		}
		// Cover every row: see screen.
		lines = append(lines, make([]string, max(0, m.height-len(lines)))...)
		return strings.Join(lines, "\n")
	}

	if fill {
		lines = append(lines, make([]string, spare)...)
		return m.box(lines, title, content)
	}
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center,
		m.box(lines, title, content))
}

// bar pads banner lines to width in the banner's style.
func (m model) bar(lines []string, width int) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		// The mark on a line cut short is unstyled, and would leave a hole.
		tail := ""
		if cut, ok := strings.CutSuffix(l, "…"); ok {
			l, tail = cut, "…"
		}
		pad := max(0, width-ansi.StringWidth(l)-ansi.StringWidth(tail))
		out[i] = l + m.bannerStyle.Render(tail+strings.Repeat(" ", pad))
	}
	return out
}

// box draws the border around lines, each content columns wide.
func (m model) box(lines []string, title string, content int) string {
	c, st := m.border.chars, m.border.style
	span := content + 2
	top := st.Render(c.TopLeft + strings.Repeat(c.Top, span) + c.TopRight)
	if title != "" {
		title = ansi.Truncate(title, span-4, "…")
		rest := span - 3 - ansi.StringWidth(title)
		top = st.Render(c.TopLeft+c.Top) + " " + st.Bold(true).Render(title) + " " +
			st.Render(strings.Repeat(c.Top, rest)+c.TopRight)
	}
	out := []string{top}
	for _, l := range lines {
		pad := strings.Repeat(" ", max(0, content-ansi.StringWidth(l)))
		out = append(out, st.Render(c.Left)+" "+l+pad+" "+st.Render(c.Right))
	}
	out = append(out, st.Render(c.BottomLeft+strings.Repeat(c.Bottom, span)+c.BottomRight))
	return strings.Join(out, "\n")
}
