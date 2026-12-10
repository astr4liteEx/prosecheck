// Package spell checks spelling and grammar with Harper, offline, and
// reports each lint as a warning. Markdown documents have their code and
// frontmatter skipped, and their pieces (an report finding's title and image
// captions) checked too; plain text is checked whole. A shipped pentest
// word list is always on, and spelling hits inside hostnames, IPs and URLs
// are dropped.
package spell

import (
	"context"
	_ "embed"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/astr4liteEx/report/sdk"

	"github.com/astr4liteEx/prosecheck/backend"
	"github.com/astr4liteEx/prosecheck/doc"
)

// Backend is the backend's name in the versions file.
const Backend = "harper-cli"

// Dialects are the English dialects Harper knows. gb is the default.
var Dialects = []string{"gb", "us", "au", "ca", "in"}

// ShippedOff are the Harper rules spell turns off: UseTitleCase (headings
// in sentence case are on purpose) and SentenceCapitalization (the dots in
// hostnames, and lowercase tool names, read as sentence ends). Enable turns
// one back on.
var ShippedOff = []string{"SentenceCapitalization", "UseTitleCase"}

//go:embed words.txt
var shippedWords string

// ShippedWords is the shipped word list, as the file holds it.
func ShippedWords() string { return shippedWords }

// Options are spell's settings. Rules are named as Harper names them
// (SpellCheck), optionally prefixed (spell/SpellCheck).
type Options struct {
	// Dialect is one of Dialects; empty means gb.
	Dialect         string
	Disable, Enable []string
	// Words are accepted words, one token each, added to the shipped list.
	Words []string
}

// RuleID is a rule as Harper names it: SpellCheck for spell/SpellCheck.
func RuleID(s string) string {
	if i := strings.LastIndexByte(s, '/'); i >= 0 {
		return s[i+1:]
	}
	return s
}

// Ignored are the shipped-off rules and Disable, less those Enable turns
// back on, sorted: Harper's --ignore.
func Ignored(o Options) []string {
	on := map[string]bool{}
	for _, r := range o.Enable {
		on[RuleID(r)] = true
	}
	var out []string
	for _, r := range append(slices.Clone(ShippedOff), o.Disable...) {
		if r = RuleID(r); !on[r] && !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	slices.Sort(out)
	return out
}

// WordList is Harper's user dictionary: the shipped list, then each of
// lists, one token per line. Comments and blank lines go, and each entry is
// trimmed: Harper takes a whole line as the word.
func WordList(lists ...[]string) string {
	var b strings.Builder
	seen := map[string]bool{}
	add := func(w string) {
		w = strings.TrimSpace(w)
		if w == "" || strings.HasPrefix(w, "#") || seen[w] {
			return
		}
		seen[w] = true
		b.WriteString(w + "\n")
	}
	for l := range strings.Lines(shippedWords) {
		add(l)
	}
	for _, list := range lists {
		for _, w := range list {
			add(w)
		}
	}
	return b.String()
}

// input is one path in the Harper call: a document, or the extra file of
// its pieces.
type input struct {
	d      *doc.Doc
	pieces []doc.Piece // nil for the document itself
	name   string      // its staged name
}

// Check checks the documents with one Harper call. Problems carry the
// document's path and rev, the short rule name (SpellCheck), a byte column
// and end column where Harper's match is found, and the replacements it
// suggests; every one is a warning. A rule Harper doesn't have in Disable
// is a *doc.Bad.
func Check(ctx context.Context, b *backend.Backend, docs []*doc.Doc, o Options) ([]sdk.Problem, error) {
	if len(docs) == 0 {
		return nil, nil
	}
	dialect := o.Dialect
	if dialect == "" {
		dialect = "gb"
	}
	if !slices.Contains(Dialects, dialect) {
		return nil, &doc.Bad{Key: []string{"dialect"}, Problem: fmt.Sprintf("%s: use one of %s", dialect, strings.Join(Dialects, ", "))}
	}
	// Each document, then each extra file of pieces. Harper skips a
	// Markdown file's frontmatter, so the title has to come separately.
	var inputs []input
	for i, d := range docs {
		inputs = append(inputs, input{d: d, name: doc.StageName(i, d)})
	}
	for _, d := range docs {
		if len(d.Pieces) > 0 {
			inputs = append(inputs, input{d: d, pieces: d.Pieces, name: filepath.Join("in", fmt.Sprintf("extra-%d.md", len(inputs)))})
		}
	}
	hargs := []string{"lint", "--format", "json", "--dialect", dialect, "--user-dict-path", "words.txt"}
	if ign := Ignored(o); len(ign) > 0 {
		hargs = append(hargs, "--ignore", strings.Join(ign, ","))
	}
	hargs = append(hargs, "--")
	for _, in := range inputs {
		hargs = append(hargs, in.name)
	}
	words := WordList(o.Words)
	res, err := b.Run(ctx, backend.Opts{
		Args: hargs,
		Stage: func(dir string) error {
			if err := os.WriteFile(filepath.Join(dir, "words.txt"), []byte(words), 0o600); err != nil {
				return err
			}
			if err := doc.Stage(dir, docs); err != nil {
				return err
			}
			for _, in := range inputs {
				if in.pieces == nil {
					continue
				}
				var texts []string
				for _, p := range in.pieces {
					texts = append(texts, p.Text)
				}
				// One paragraph each: piece n is on line 2n+1.
				body := strings.Join(texts, "\n\n") + "\n"
				if err := os.WriteFile(filepath.Join(dir, in.name), []byte(body), 0o600); err != nil {
					return err
				}
			}
			return nil
		},
	})
	if err != nil {
		return nil, err
	}
	if bad := unknownRules(res.Stderr); len(bad) > 0 {
		return nil, &doc.Bad{Key: []string{"disable"}, Problem: "Harper has no rule " + strings.Join(bad, ", ")}
	}
	if res.Code > 1 {
		return nil, fmt.Errorf("harper-cli failed (exit %d): %s", res.Code, doc.FirstLine(res.Stderr, "Note: "))
	}
	results, err := parseHarper(res.Stdout, len(inputs))
	if err != nil {
		return nil, fmt.Errorf("%v (%s)", err, doc.FirstLine(res.Stderr, "Note: "))
	}

	var out []sdk.Problem
	for i, hf := range results {
		in := inputs[i]
		d := in.d
		for _, l := range hf.Lints {
			p := sdk.Problem{
				Path: d.Path, Rule: l.Rule, Level: sdk.Warning,
				Message: l.Message, Suggestions: suggestions(l.Suggestions), Rev: d.Rev,
			}
			if in.pieces == nil {
				p.Line = l.Line
				if l.Line > 0 && l.Column > 0 {
					p.Column = doc.ByteColumn(d.Line(l.Line), l.Column)
				}
			} else {
				n := (l.Line - 1) / 2
				if l.Line < 1 || (l.Line-1)%2 != 0 || n >= len(in.pieces) {
					return nil, fmt.Errorf("harper-cli reported line %d of the title and captions of %s, which has %d", l.Line, d.Path, len(in.pieces))
				}
				pc := in.pieces[n]
				p.Line = pc.Line
				if pc.Col > 0 && l.Column > 0 {
					p.Column = pc.Col + doc.ByteColumn(pc.Text, l.Column) - 1
				}
			}
			// A token isn't a word: a key or hash Harper flags would be
			// echoed in its message. The secrets check reports it.
			if TokenLike(l.MatchedText) {
				continue
			}
			p.Message = MaskTokens(p.Message)
			line := d.Line(p.Line)
			if p.Column > 0 && l.MatchedText != "" && strings.HasPrefix(line[min(p.Column-1, len(line)):], l.MatchedText) {
				p.EndColumn = p.Column + len(l.MatchedText) - 1
				if l.Rule == "SpellCheck" && InHostname(line, p.Column, len(l.MatchedText)) {
					continue
				}
			}
			out = append(out, p)
		}
	}
	return out, nil
}

// harperFile is one entry of Harper's --format json array; the array is in
// input order, and file holds only the base name.
type harperFile struct {
	File  string       `json:"file"`
	Lints []harperLint `json:"lints"`
}

type harperLint struct {
	Rule        string   `json:"rule"`
	Line        int      `json:"line"`
	Column      int      `json:"column"` // 1-based, in code points
	Message     string   `json:"message"`
	Suggestions []string `json:"suggestions"`
	MatchedText string   `json:"matched_text"`
}

func parseHarper(stdout []byte, inputs int) ([]harperFile, error) {
	var out []harperFile
	if err := json.Unmarshal(stdout, &out); err != nil {
		return nil, fmt.Errorf("harper-cli wrote output prosecheck can't read: %v", err)
	}
	if len(out) != inputs {
		return nil, fmt.Errorf("harper-cli answered for %d files, not %d", len(out), inputs)
	}
	return out, nil
}

var replaceWith = regexp.MustCompile(`^Replace with: “(.*)”$`)

// suggestions are the replacements in Harper's display strings ("Replace
// with: “receive”"); its other kinds (removals, insertions) aren't
// replacement text, so they go.
func suggestions(ss []string) []string {
	var out []string
	for _, s := range ss {
		if m := replaceWith.FindStringSubmatch(s); m != nil {
			out = append(out, m[1])
		}
	}
	return out
}

var unknownRule = regexp.MustCompile(`Cannot disable unknown rule '([^']*)'`)

// unknownRules are the rules Harper's stderr says --ignore named but it
// doesn't have.
func unknownRules(stderr []byte) []string {
	var out []string
	for _, m := range unknownRule.FindAllSubmatch(stderr, -1) {
		out = append(out, string(m[1]))
	}
	return out
}

var (
	dottedName = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)+$`)
	// hostTrim is what can sit around a hostname or URL in prose.
	hostTrim = "()[]{}<>\"'`,;:!?.*_"
)

// InHostname reports whether the bytes from col (1-based) for n bytes sit
// inside a hostname, IP or URL: the whitespace-separated token around them,
// stripped of surrounding punctuation, holds "://" or is a dotted name.
// Harper splits acme-web01.acme.local into words and flags web01.
func InHostname(line string, col, n int) bool {
	start, end := col-1, col-1+n
	if start < 0 || end > len(line) {
		return false
	}
	for start > 0 && !isSpace(line[start-1]) {
		start--
	}
	for end < len(line) && !isSpace(line[end]) {
		end++
	}
	tok := strings.Trim(line[start:end], hostTrim)
	return strings.Contains(tok, "://") || dottedName.MatchString(tok)
}

func isSpace(b byte) bool { return b == ' ' || b == '\t' || b == '\r' || b == '\n' }

// token is a run of the characters keys, hashes and base64 are made of.
var token = regexp.MustCompile("[A-Za-z0-9+/=_-]{12,}")

// TokenLike reports whether w looks like a key, hash or encoded value
// rather than a word: 12 or more key characters, with letters and digits
// both, and few dashes (CVE-2024-3094 is a word to a reader).
func TokenLike(w string) bool {
	if !token.MatchString(w) || len(token.FindString(w)) != len(w) {
		return false
	}
	letters, digits := 0, 0
	for _, r := range w {
		switch {
		case unicode.IsLetter(r):
			letters++
		case unicode.IsDigit(r):
			digits++
		}
	}
	return letters > 0 && digits > 0 && strings.Count(w, "-") < 2
}

// quoted is a backtick-quoted span in a Harper message.
var quoted = regexp.MustCompile("`([^`]*)`")

// MaskTokens shows each token-like quoted span in msg as a masked preview
// (first four characters and the length), as the secrets check does.
func MaskTokens(msg string) string {
	return quoted.ReplaceAllStringFunc(msg, func(q string) string {
		w := q[1 : len(q)-1]
		if !TokenLike(w) {
			return q
		}
		r := []rune(w)
		return fmt.Sprintf("`%s…(%d chars)`", string(r[:4]), len(r))
	})
}
