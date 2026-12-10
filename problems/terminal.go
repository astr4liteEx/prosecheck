package problems

// The terminal view, in report's look (report's internal/cli): problems
// compiler-style on stderr, with the source line and a caret under the
// problem, then "N errors, M warnings". The terminal's own ANSI colours, so
// output follows the user's theme; colour is dropped under NO_COLOR or
// TERM=dumb. Records are never styled.

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"

	"github.com/astr4liteEx/report/sdk"
)

var (
	red    = lipgloss.Color("1")
	yellow = lipgloss.Color("3")
	blue   = lipgloss.Color("4")

	bold         = lipgloss.NewStyle().Bold(true)
	errorStyle   = lipgloss.NewStyle().Foreground(red).Bold(true)
	warningStyle = lipgloss.NewStyle().Foreground(yellow).Bold(true)
	gutterStyle  = lipgloss.NewStyle().Foreground(blue)
)

// IsTerminal reports whether w is a terminal. It asks the terminal driver:
// a character device isn't enough, since /dev/null is one too.
func IsTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(f.Fd())
}

// Styled wraps a terminal writer so colour follows NO_COLOR and TERM, and
// everything is plain when w isn't a terminal.
func Styled(w io.Writer) io.Writer {
	return colorprofile.NewWriter(w, os.Environ())
}

// Source gives the text of line n of the document at path, for showing a
// problem under it; false when there's none to show.
type Source func(path string, line int) (string, bool)

// WriteDiagnostics prints problems compiler-style, in the order given:
//
//	warning[spell/SpellCheck] Did you mean to spell `recieved` this way?
//	  --> notes.md:3:12
//	   |
//	 3 | The client recieved a reset email.
//	   |            ^^^^^^^^
//
// then "N errors, M warnings" if there were any. w should be Styled.
func WriteDiagnostics(w io.Writer, ps []sdk.Problem, src Source) {
	var b strings.Builder
	errors, warnings := 0, 0
	for _, p := range ps {
		style, level := warningStyle, "warning"
		if p.Level == sdk.Error {
			style, level = errorStyle, "error"
			errors++
		} else {
			warnings++
		}
		if p.Rule != "" {
			level += "[" + p.Rule + "]"
		}
		b.WriteString(style.Render(level) + " " + bold.Render(Clean(p.Message)) + "\n")
		if p.Path != "" {
			b.WriteString("  " + gutterStyle.Render("-->") + " " + CleanLine(Where(p)) + "\n")
		}
		if line, ok := source(src, p); ok {
			num := strconv.Itoa(p.Line)
			pad := strings.Repeat(" ", len(num))
			bar := gutterStyle.Render("|")
			b.WriteString(pad + "  " + bar + "\n")
			b.WriteString(" " + gutterStyle.Render(num) + " " + bar + " " + CleanLine(line) + "\n")
			if p.Column > 0 && p.Column <= len(line)+1 {
				n := 1
				if p.EndColumn >= p.Column {
					n = p.EndColumn - p.Column + 1
				}
				// The caret sits under the column's character, counted in
				// screen cells, as the line shows.
				b.WriteString(pad + "  " + bar + " " + strings.Repeat(" ", ansi.StringWidth(CleanLine(line[:p.Column-1]))) + style.Render(strings.Repeat("^", n)) + "\n")
			}
		}
		b.WriteString("\n")
	}
	if errors+warnings > 0 {
		var parts []string
		if errors > 0 {
			parts = append(parts, errorStyle.Render(count(errors, "error")))
		}
		if warnings > 0 {
			parts = append(parts, warningStyle.Render(count(warnings, "warning")))
		}
		b.WriteString(strings.Join(parts, ", ") + "\n")
	}
	_, _ = io.WriteString(w, b.String())
}

func source(src Source, p sdk.Problem) (string, bool) {
	if src == nil || p.Path == "" || p.Line < 1 {
		return "", false
	}
	return src(p.Path, p.Line)
}

func count(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}

// Clean makes text safe to print on a terminal, as report does: control
// characters other than newline and tab, and the bidirectional controls
// that reorder what a line shows, are written as visible escapes (\x1b,
// ‮), and bytes that aren't UTF-8 as \xNN. Documents and messages are
// text anyone may have written; nothing in them may drive the terminal.
func Clean(s string) string {
	if clean(s) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && n == 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case unsafe(r):
			if r < 0x100 {
				fmt.Fprintf(&b, `\x%02x`, r)
			} else {
				fmt.Fprintf(&b, `\u%04x`, r)
			}
		default:
			b.WriteString(s[i : i+n])
		}
		i += n
	}
	return b.String()
}

// CleanLine is Clean on one line: newlines and tabs become spaces.
func CleanLine(s string) string {
	return Clean(strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(s))
}

func clean(s string) bool {
	for _, r := range s {
		if r == utf8.RuneError || unsafe(r) {
			return false
		}
	}
	return true
}

func unsafe(r rune) bool {
	switch {
	case r == '\n' || r == '\t':
		return false
	case r < 0x20 || r == 0x7f || r >= 0x80 && r < 0xa0:
		return true
	case r == 0x061c || r == 0x200e || r == 0x200f || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069:
		return true
	}
	return false
}
