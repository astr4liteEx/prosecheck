// Package style checks wording and house style with Vale. The shipped report
// style (sentence-case headings, pentest wording, product names) is on by
// default; a team adds its own Vale style folders to a styles folder and
// names them in Styles. In Markdown it checks body prose, headings, the
// frontmatter title and captions, never code; plain text is checked whole.
// It has no spelling rules: spell owns spelling.
package style

import (
	"context"
	"embed"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/astr4liteEx/report/sdk"

	"github.com/astr4liteEx/prosecheck/backend"
	"github.com/astr4liteEx/prosecheck/doc"
)

// Backend is the backend's name in the versions file.
const Backend = "vale"

// Shipped is the built-in style's name.
const Shipped = "report"

// shipped holds the built-in style, which every run that names it stages.
//
//go:embed styles
var shipped embed.FS

// ShippedFS is the shipped style's folder.
func ShippedFS() fs.FS {
	sub, err := fs.Sub(shipped, "styles/"+Shipped)
	if err != nil {
		panic(err)
	}
	return sub
}

// Options are style's settings. Rules are named as Vale names them
// (report.Terms), optionally prefixed (style/report.Terms).
type Options struct {
	// Styles are the styles to check with; empty means the shipped one.
	Styles []string
	// Dir holds the user's or team's style folders, <Dir>/<Name>/.
	Dir             string
	Disable, Enable []string
	// Suggestions reports Vale's suggestion-level alerts too.
	Suggestions bool
}

func (o Options) styles() []string {
	if len(o.Styles) == 0 {
		return []string{Shipped}
	}
	return o.Styles
}

// RuleID is a rule as Vale names it: report.Terms for style/report.Terms.
func RuleID(s string) string {
	if i := strings.LastIndexByte(s, '/'); i >= 0 {
		return s[i+1:]
	}
	return s
}

func (o Options) disabled(rule string) bool {
	r := RuleID(rule)
	has := func(list []string) bool {
		return slices.ContainsFunc(list, func(s string) bool { return RuleID(s) == r })
	}
	return has(o.Disable) && !has(o.Enable)
}

// CheckStyles is the first style Options name that can't be used, as a
// *doc.Bad: one with no folder in Dir. A folder in Dir named like the
// shipped style is ignored, since the shipped one always wins; the notice
// says so.
func CheckStyles(o Options) (notice string, err error) {
	for i, name := range o.styles() {
		if name == Shipped {
			if o.Dir == "" {
				continue
			}
			if st, err := os.Stat(filepath.Join(o.Dir, name)); err == nil && st.IsDir() {
				notice = fmt.Sprintf("ignored %s: report is the shipped style; give yours another name", filepath.Join(o.Dir, name))
			}
			continue
		}
		where := o.Dir
		if where == "" {
			where = "(no styles folder)"
		}
		st, err := os.Stat(filepath.Join(o.Dir, name))
		if o.Dir == "" || err != nil || !st.IsDir() {
			return "", &doc.Bad{Key: []string{"styles", fmt.Sprint(i)}, Problem: fmt.Sprintf("no style %s in %s", name, where)}
		}
	}
	return notice, nil
}

// stageStyles writes the styles in use into dir/styles and returns each
// one's rule names (Style.Rule).
func stageStyles(dir string, o Options) (map[string][]string, error) {
	out := map[string][]string{}
	root := filepath.Join(dir, "styles")
	for _, name := range o.styles() {
		var src fs.FS
		if name == Shipped {
			src = ShippedFS()
		} else {
			src = os.DirFS(filepath.Join(o.Dir, name))
		}
		if err := os.CopyFS(filepath.Join(root, name), src); err != nil {
			return nil, fmt.Errorf("copying style %s: %w", name, err)
		}
		rules, err := fs.Glob(src, "*.yml")
		if err != nil {
			return nil, err
		}
		for _, r := range rules {
			out[name] = append(out[name], name+"."+strings.TrimSuffix(r, ".yml"))
		}
	}
	return out, nil
}

// INI is the run's whole Vale config: only the staged styles, the title as
// the one frontmatter key checked, code skipped, and a line per rule
// Options turn off (NO) or back on (YES).
func INI(o Options) string {
	minLevel := "warning"
	if o.Suggestions {
		minLevel = "suggestion"
	}
	var b strings.Builder
	b.WriteString("# Written by prosecheck for one run.\n")
	b.WriteString("StylesPath = styles\n")
	fmt.Fprintf(&b, "MinAlertLevel = %s\n", minLevel)
	b.WriteString("IgnoredScopes = ~text.frontmatter.title, code, tt\n\n")
	b.WriteString("[*.{md,txt}]\n")
	fmt.Fprintf(&b, "BasedOnStyles = %s\n", strings.Join(o.styles(), ", "))
	var lines []string
	for _, r := range o.Disable {
		if o.disabled(r) {
			lines = append(lines, RuleID(r)+" = NO")
		}
	}
	for _, r := range o.Enable {
		lines = append(lines, RuleID(r)+" = YES")
	}
	slices.Sort(lines)
	for _, l := range slices.Compact(lines) {
		b.WriteString(l + "\n")
	}
	return b.String()
}

// unknownRules are the Disable and Enable entries that aren't a rule of a
// style in use, by setting key.
func unknownRules(o Options, rules map[string][]string) (string, []string) {
	known := map[string]bool{}
	for _, rs := range rules {
		for _, r := range rs {
			known[r] = true
		}
	}
	for _, list := range []struct {
		key   string
		rules []string
	}{{"disable", o.Disable}, {"enable", o.Enable}} {
		var bad []string
		for _, r := range list.rules {
			if !known[RuleID(r)] {
				bad = append(bad, RuleID(r))
			}
		}
		if len(bad) > 0 {
			return list.key, bad
		}
	}
	return "", nil
}

// stage writes the styles, checks the rule names against them, and writes
// the config.
func stage(dir string, o Options) error {
	rules, err := stageStyles(dir, o)
	if err != nil {
		return err
	}
	if key, bad := unknownRules(o, rules); bad != nil {
		return &doc.Bad{Key: []string{key}, Problem: "not a rule of the styles in use: " + strings.Join(bad, ", ")}
	}
	return os.WriteFile(filepath.Join(dir, ".vale.ini"), []byte(INI(o)), 0o600)
}

// Check checks the documents with one Vale call. Problems carry the
// document's path and rev, the short rule name (report.Terms), byte columns,
// and Vale's suggestions; Vale's errors are errors, the rest warnings. A
// style that can't be used, or a rule in Disable or Enable that no style in
// use has, is a *doc.Bad, even with no documents.
func Check(ctx context.Context, b *backend.Backend, docs []*doc.Doc, o Options) ([]sdk.Problem, error) {
	if _, err := CheckStyles(o); err != nil {
		return nil, err
	}
	if len(docs) == 0 {
		// Still check the settings, so a typo in a rule name shows.
		dir, err := os.MkdirTemp("", "prosecheck-style-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(dir)
		return nil, stage(dir, o)
	}
	vargs := []string{"--no-global", "--config", ".vale.ini", "--output=JSON", "--no-exit", "--"}
	for i, d := range docs {
		vargs = append(vargs, doc.StageName(i, d))
	}
	res, err := b.Run(ctx, backend.Opts{Args: vargs, Stage: func(dir string) error {
		if err := stage(dir, o); err != nil {
			return err
		}
		return doc.Stage(dir, docs)
	}})
	if err != nil {
		return nil, err
	}
	if res.Code != 0 {
		return nil, fmt.Errorf("vale failed (exit %d): %s", res.Code, valeFailure(res.Stderr))
	}
	alerts, err := parseVale(res.Stdout)
	if err != nil {
		return nil, err
	}
	var out []sdk.Problem
	for _, path := range slices.Sorted(mapKeys(alerts)) {
		i := doc.Index(path, len(docs))
		if i < 0 {
			return nil, fmt.Errorf("vale reported %s, which prosecheck didn't stage", path)
		}
		d := docs[i]
		for _, a := range alerts[path] {
			p := sdk.Problem{
				Path: d.Path, Line: a.Line, Rule: a.Check,
				Level: sdk.Warning, Message: a.Message, Suggestions: a.Suggestions, Rev: d.Rev,
			}
			if len(a.Suggestions) == 0 {
				p.Suggestions = nil
			}
			if a.Severity == "error" {
				p.Level = sdk.Error
			}
			if line := d.Line(a.Line); len(a.Span) == 2 && a.Span[0] > 0 && line != "" {
				p.Column = doc.ByteColumn(line, a.Span[0])
				// A match across a line break ends past this line.
				p.EndColumn = min(doc.ByteColumn(line, a.Span[1]+1)-1, len(line))
				if p.EndColumn < p.Column {
					p.EndColumn = 0
				}
			}
			out = append(out, p)
		}
	}
	return out, nil
}

// IsBad reports whether err is a setting problem rather than Vale failing.
func IsBad(err error) bool {
	_, ok := errors.AsType[*doc.Bad](err)
	return ok
}

func mapKeys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// alert is one entry of Vale's --output=JSON, which is keyed by the path as
// given and leaves out files with no alerts.
type alert struct {
	Check       string   `json:"Check"`
	Message     string   `json:"Message"`
	Severity    string   `json:"Severity"`
	Match       string   `json:"Match"`
	Line        int      `json:"Line"`
	Span        []int    `json:"Span"` // [start, end], 1-based, inclusive, in code points
	Suggestions []string `json:"Suggestions"`
}

func parseVale(stdout []byte) (map[string][]alert, error) {
	out := map[string][]alert{}
	if err := json.Unmarshal(stdout, &out); err != nil {
		return nil, fmt.Errorf("vale wrote output prosecheck can't read: %v", err)
	}
	return out, nil
}

// valeError is the JSON error Vale writes on stderr for a config problem.
type valeError struct {
	Text string `json:"Text"`
	Code string `json:"Code"`
}

func valeFailure(stderr []byte) string {
	var e valeError
	if json.Unmarshal(stderr, &e) == nil && e.Text != "" {
		return e.Code + " " + e.Text
	}
	return doc.FirstLine(stderr)
}
