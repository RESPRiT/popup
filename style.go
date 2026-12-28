package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

var (
	colorNames = []string{"black", "red", "green", "yellow", "blue", "magenta", "cyan", "white"}
	hexColor   = regexp.MustCompile(`^#([0-9a-f]{3}|[0-9a-f]{6})$`)
)

func parseColor(s string) (lipgloss.Color, bool) {
	if s == "gray" || s == "grey" {
		return "8", true
	}
	name, bright := strings.CutPrefix(s, "bright-")
	for i, n := range colorNames {
		if n == name {
			if bright {
				i += 8
			}
			return lipgloss.Color(strconv.Itoa(i)), true
		}
	}
	if n, err := strconv.Atoi(s); err == nil && n >= 0 && n <= 255 {
		return lipgloss.Color(strconv.Itoa(n)), true
	}
	return lipgloss.Color(s), hexColor.MatchString(s)
}

// parseStyle reads a style such as "bold yellow on black".
func parseStyle(spec string) (lipgloss.Style, error) {
	st := lipgloss.NewStyle()
	words := strings.Fields(strings.ToLower(spec))
	for i := 0; i < len(words); i++ {
		switch w := words[i]; w {
		case "bold":
			st = st.Bold(true)
		case "dim":
			st = st.Faint(true)
		case "italic":
			st = st.Italic(true)
		case "underline":
			st = st.Underline(true)
		case "strike":
			st = st.Strikethrough(true)
		case "reverse":
			st = st.Reverse(true)
		case "on":
			i++
			if i == len(words) {
				return st, fmt.Errorf(`"on" needs a color after it`)
			}
			c, ok := parseColor(words[i])
			if !ok {
				return st, fmt.Errorf("unknown color %q", words[i])
			}
			st = st.Background(c)
		default:
			c, ok := parseColor(w)
			if !ok {
				return st, fmt.Errorf("unknown style word %q", w)
			}
			st = st.Foreground(c)
		}
	}
	return st, nil
}

type border struct {
	none  bool
	chars lipgloss.Border
	style lipgloss.Style
}

// parseBorder reads a shape and style words in any order: "double red".
func parseBorder(spec string) (border, error) {
	b := border{chars: lipgloss.RoundedBorder()}
	var rest []string
	for _, w := range strings.Fields(strings.ToLower(spec)) {
		switch w {
		case "rounded":
			b.chars = lipgloss.RoundedBorder()
		case "square":
			b.chars = lipgloss.NormalBorder()
		case "thick":
			b.chars = lipgloss.ThickBorder()
		case "double":
			b.chars = lipgloss.DoubleBorder()
		case "none":
			b.none = true
		default:
			rest = append(rest, w)
		}
	}
	var err error
	b.style, err = parseStyle(strings.Join(rest, " "))
	return b, err
}
