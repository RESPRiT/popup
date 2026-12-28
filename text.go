package main

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/charmbracelet/lipgloss"
	"github.com/rivo/uniseg"
)

// link matches an escaped bracket, or [label](scheme:target).
var link = regexp.MustCompile(`\\\[|\[([^\[\]\n]+)\]\(([A-Za-z][A-Za-z0-9+.-]*:[^\s()]+)\)`)

// clean drops control characters, so that text cannot smuggle in escape
// sequences, and turns tabs into spaces. Newlines stay.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n':
			return r
		case r == '\t':
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, s)
}

// oneLine is clean with newlines flattened too.
func oneLine(s string) string { return strings.ReplaceAll(clean(s), "\n", " ") }

// cell is one grapheme cluster and the link it belongs to, if any.
type cell struct {
	text  string
	width int
	url   string
	id    int // tells apart neighboring links to the same URL
}

func appendCells(cells []cell, s, url string, id int) []cell {
	for s != "" {
		g, rest, w, _ := uniseg.FirstGraphemeClusterInString(s, -1)
		cells = append(cells, cell{g, w, url, id})
		s = rest
	}
	return cells
}

func parseText(s string) []cell {
	s = clean(s)
	var cells []cell
	pos := 0
	for i, m := range link.FindAllStringSubmatchIndex(s, -1) {
		cells = appendCells(cells, s[pos:m[0]], "", 0)
		if m[2] < 0 {
			cells = appendCells(cells, "[", "", 0)
		} else {
			cells = appendCells(cells, s[m[2]:m[3]], s[m[4]:m[5]], i+1)
		}
		pos = m[1]
	}
	return appendCells(cells, s[pos:], "", 0)
}

// wrap breaks cells into lines at most width wide, at spaces where possible.
// Runs of spaces inside a line are kept.
func wrap(cells []cell, width int) [][]cell {
	var lines [][]cell
	start, used, space := 0, 0, -1
	for i := 0; i < len(cells); i++ {
		c := cells[i]
		if c.text == "\n" {
			lines = append(lines, cells[start:i])
			start, used, space = i+1, 0, -1
			continue
		}
		if used+c.width > width && i > start {
			end := i
			if c.text != " " && space > start {
				end = space
			}
			next := end
			for next < len(cells) && cells[next].text == " " {
				next++
			}
			for end > start && cells[end-1].text == " " {
				end--
			}
			lines = append(lines, cells[start:end])
			start, used, space = next, 0, -1
			i = next - 1
			continue
		}
		if c.text == " " {
			space = i
		}
		used += c.width
	}
	return append(lines, cells[start:])
}

// renderText wraps s and styles it. Each line opens and closes its own link,
// and the shared id lets the terminal treat a wrapped link as one.
func renderText(s string, st lipgloss.Style, width int) []string {
	if s == "" {
		return nil
	}
	var out []string
	for _, line := range wrap(parseText(s), width) {
		var b strings.Builder
		for i := 0; i < len(line); {
			first, text := line[i], ""
			for ; i < len(line) && line[i].id == first.id; i++ {
				text += line[i].text
			}
			if first.url == "" {
				b.WriteString(st.Render(text))
				continue
			}
			// Underlined by hand: lipgloss would style every rune separately.
			fmt.Fprintf(&b, "\x1b]8;id=popup%d;%s\x1b\\\x1b[4m%s\x1b[24m\x1b]8;;\x1b\\",
				first.id, first.url, st.Render(text))
		}
		out = append(out, b.String())
	}
	return out
}
