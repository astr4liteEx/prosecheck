// Package lint lints Markdown with rumdl: every document is checked as
// Markdown, with a rule set fitted to pentest write-ups, and each lint is a
// warning. Diff gives the fixes rumdl would make, without changing
// anything.
package lint

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json/v2"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/astr4liteEx/report/sdk"

	"github.com/astr4liteEx/prosecheck/backend"
	"github.com/astr4liteEx/prosecheck/doc"
)

// Backend is the backend's name in the versions file.
const Backend = "rumdl"

// ShippedOff are the rules lint turns off, because they fight pentest
// content or report's format: MD013 line length, MD014 `$` commands without
// output, MD036 bold step labels, MD040 fences without a language (raw
// pastes), MD041 and MD043 (frontmatter and fixed section headings).
// Enable turns one back on.
var ShippedOff = []string{"MD013", "MD014", "MD036", "MD040", "MD041", "MD043"}

// args are the flags every call passes: no cache, only the staged config,
// absolute paths out, no code-block tools (they run other programs), and
// an option rumdl doesn't know is an error rather than a warning it works
// around.
var args = []string{
	"check", "--no-cache", "--config", "rumdl.toml", "--show-full-path",
	"--no-code-block-tools", "--deny-config-warnings",
}

// Options are lint's settings. Rules are named as rumdl names them (MD033,
// any case), optionally prefixed (lint/MD033).
type Options struct {
	Disable, Enable []string
	// Options are rumdl's per-rule options, by rule: {MD007: {indent: 4}}.
	Options map[string]map[string]any
}

// RuleID is a rule as rumdl names it: MD033 for md033 or lint/MD033.
func RuleID(s string) string {
	if i := strings.LastIndexByte(s, '/'); i >= 0 {
		s = s[i+1:]
	}
	return strings.ToUpper(s)
}

// Disabled are the shipped-off rules and Disable, less those Enable turns
// back on, sorted.
func Disabled(o Options) []string {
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

// Config is the rumdl.toml for the options: the disabled rules, then a
// table per rule in Options. A value TOML can't hold is a *doc.Bad.
func Config(o Options) (string, error) {
	var b strings.Builder
	b.WriteString("# Written by prosecheck for one run.\n[global]\ndisable = ")
	writeValue(&b, toAny(Disabled(o)))
	b.WriteString("\n")
	for _, rule := range slices.Sorted(mapKeys(o.Options)) {
		fmt.Fprintf(&b, "\n[%s]\n", rule)
		opts := o.Options[rule]
		for _, k := range slices.Sorted(mapKeys(opts)) {
			b.WriteString(tomlKey(k) + " = ")
			if err := writeValue(&b, opts[k]); err != nil {
				return "", &doc.Bad{Key: []string{"options", rule, k}, Problem: err.Error()}
			}
			b.WriteString("\n")
		}
	}
	return b.String(), nil
}

// call runs rumdl on the documents, all staged as Markdown, with extra
// arguments.
func call(ctx context.Context, b *backend.Backend, docs []*doc.Doc, o Options, extra ...string) (backend.Result, error) {
	toml, err := Config(o)
	if err != nil {
		return backend.Result{}, err
	}
	// A document with a file is linted where it is, so MD057 finds the
	// files its relative links name; the rest are staged. rumdl reads only
	// the staged config either way (--config, --no-cache).
	var paths []string
	for i, d := range docs {
		if d.File != "" {
			paths = append(paths, d.File)
			continue
		}
		paths = append(paths, filepath.Join("in", fmt.Sprintf("%d.md", i)))
	}
	rargs := append(append(slices.Clone(args), extra...), "--")
	res, err := b.Run(ctx, backend.Opts{
		Args: append(rargs, paths...),
		Stage: func(dir string) error {
			if err := os.WriteFile(filepath.Join(dir, "rumdl.toml"), []byte(toml), 0o600); err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Join(dir, "in"), 0o700); err != nil {
				return err
			}
			for i, d := range docs {
				if d.File == "" {
					if err := os.WriteFile(filepath.Join(dir, paths[i]), d.Text, 0o600); err != nil {
						return err
					}
				}
			}
			return nil
		},
	})
	if err != nil {
		return res, err
	}
	if bad := configProblem(res.Stderr); bad != nil {
		return res, bad
	}
	if res.Code > 1 {
		return res, fmt.Errorf("rumdl failed (exit %d): %s", res.Code, doc.FirstLine(res.Stderr))
	}
	return res, nil
}

// Check lints the documents. Problems carry the document's path and rev,
// the short rule name (MD033) and a byte column; every one is a warning.
func Check(ctx context.Context, b *backend.Backend, docs []*doc.Doc, o Options) ([]sdk.Problem, error) {
	if len(docs) == 0 {
		return nil, nil
	}
	res, err := call(ctx, b, docs, o, "--output-format", "json-lines")
	if err != nil {
		return nil, err
	}
	hits, err := parseHits(res.Stdout)
	if err != nil {
		return nil, err
	}
	type hit struct {
		doc int
		p   sdk.Problem
	}
	var found []hit
	for _, h := range hits {
		i := index(h.File, docs)
		if i < 0 {
			return nil, fmt.Errorf("rumdl reported %s, which prosecheck didn't give it", h.File)
		}
		d := docs[i]
		p := sdk.Problem{Path: d.Path, Line: h.Line, Rule: RuleID(h.Rule), Level: sdk.Warning, Message: h.Message, Rev: d.Rev}
		if h.Line > 0 {
			p.Column = doc.ByteColumn(d.Line(h.Line), h.Column)
		}
		found = append(found, hit{i, p})
	}
	// rumdl checks files in parallel, so its order varies from run to
	// run: put the problems in the documents' order, then by place.
	slices.SortStableFunc(found, func(a, b hit) int {
		return cmp.Or(cmp.Compare(a.doc, b.doc), cmp.Compare(a.p.Line, b.p.Line), cmp.Compare(a.p.Column, b.p.Column), strings.Compare(a.p.Rule, b.p.Rule))
	})
	var out []sdk.Problem
	for _, h := range found {
		out = append(out, h.p)
	}
	return out, nil
}

// FileDiff is the unified diff of one document's fixes, without its
// header.
type FileDiff struct {
	Path  string
	Lines []string
}

// Diff gives the fixes rumdl would make, per document in path order. It
// changes nothing.
func Diff(ctx context.Context, b *backend.Backend, docs []*doc.Doc, o Options) ([]FileDiff, error) {
	if len(docs) == 0 {
		return nil, nil
	}
	res, err := call(ctx, b, docs, o, "--diff")
	if err != nil {
		return nil, err
	}
	var out []FileDiff
	for p, lines := range diffBlocks(res.Stdout) {
		i := index(p, docs)
		if i < 0 {
			return nil, fmt.Errorf("rumdl proposed a fix to %s, which prosecheck didn't give it", p)
		}
		out = append(out, FileDiff{Path: docs[i].Path, Lines: lines})
	}
	slices.SortFunc(out, func(a, b FileDiff) int { return strings.Compare(a.Path, b.Path) })
	return out, nil
}

// index is the document rumdl means by path: one passed by its file
// (symlinks resolved either way), else a staged one.
func index(path string, docs []*doc.Doc) int {
	path = filepath.Clean(path)
	real, _ := filepath.EvalSymlinks(path)
	for i, d := range docs {
		if d.File == "" {
			continue
		}
		if f := filepath.Clean(d.File); f == path || (real != "" && evalOr(f) == real) {
			return i
		}
	}
	if i := doc.Index(path, len(docs)); i >= 0 && docs[i].File == "" {
		return i
	}
	return -1
}

func evalOr(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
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

func toAny(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

var bareKey = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func tomlKey(k string) string {
	if bareKey.MatchString(k) {
		return k
	}
	q, _ := json.Marshal(k)
	return string(q)
}

// writeValue writes v, a value decoded from JSON or YAML, as TOML.
func writeValue(b *strings.Builder, v any) error {
	switch t := v.(type) {
	case string:
		q, err := json.Marshal(t)
		if err != nil {
			return err
		}
		b.Write(q)
	case bool:
		b.WriteString(strconv.FormatBool(t))
	case int:
		b.WriteString(strconv.Itoa(t))
	case float64:
		if t == math.Trunc(t) && math.Abs(t) < 1<<53 {
			b.WriteString(strconv.FormatInt(int64(t), 10))
		} else {
			b.WriteString(strconv.FormatFloat(t, 'g', -1, 64))
		}
	case []any:
		b.WriteString("[")
		for i, e := range t {
			if i > 0 {
				b.WriteString(", ")
			}
			if err := writeValue(b, e); err != nil {
				return err
			}
		}
		b.WriteString("]")
	case map[string]any:
		b.WriteString("{")
		for i, k := range slices.Sorted(mapKeys(t)) {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(tomlKey(k) + " = ")
			if err := writeValue(b, t[k]); err != nil {
				return err
			}
		}
		b.WriteString("}")
	case nil:
		return fmt.Errorf("null isn't a rumdl option value")
	default:
		return fmt.Errorf("%T isn't a rumdl option value", v)
	}
	return nil
}

// hit is one line of rumdl's json-lines output.
type hit struct {
	File     string `json:"file"`
	Line     int    `json:"line"`
	Column   int    `json:"column"`
	Rule     string `json:"rule"`
	Message  string `json:"message"`
	Severity string `json:"severity"`
}

func parseHits(stdout []byte) ([]hit, error) {
	var out []hit
	sc := bufio.NewScanner(bytes.NewReader(stdout))
	sc.Buffer(nil, 1<<24)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var h hit
		if err := json.Unmarshal(line, &h); err != nil {
			return nil, fmt.Errorf("rumdl wrote a line prosecheck can't read: %.80s", line)
		}
		out = append(out, h)
	}
	return out, sc.Err()
}

// The settings rumdl rejects, from its "[config warning]" lines.
var (
	unknownOption = regexp.MustCompile(`Unknown option for rule (MD\d+): (\S+)`)
	typeMismatch  = regexp.MustCompile(`Type mismatch for (MD\d+)\.(\S+?):`)
	unknownRule   = regexp.MustCompile(`Unknown rule in (global\.(?:disable|enable)|[^:]+): (\S+)`)
)

// configProblem is the setting behind rumdl's first config warning, or nil
// when stderr has none. rumdl validates option names and types.
func configProblem(stderr []byte) *doc.Bad {
	for line := range strings.Lines(string(stderr)) {
		msg, ok := strings.CutPrefix(strings.TrimSpace(line), "[config warning] ")
		if !ok {
			continue
		}
		if m := unknownOption.FindStringSubmatch(msg); m != nil {
			return &doc.Bad{Key: []string{"options", m[1], m[2]}, Problem: "rumdl has no option " + m[2] + " for " + m[1]}
		}
		if m := typeMismatch.FindStringSubmatch(msg); m != nil {
			return &doc.Bad{Key: []string{"options", m[1], m[2]}, Problem: strings.TrimSpace(msg[len(m[0]):])}
		}
		if m := unknownRule.FindStringSubmatch(msg); m != nil {
			if strings.HasPrefix(m[1], "global.") {
				return &doc.Bad{Key: []string{strings.TrimPrefix(m[1], "global.")}, Problem: "rumdl has no rule " + m[2]}
			}
			return &doc.Bad{Key: []string{"options", m[2]}, Problem: "rumdl has no rule " + m[2]}
		}
		return &doc.Bad{Key: []string{"options"}, Problem: msg}
	}
	return nil
}

// diffBlocks are the per-file unified diffs in rumdl's --diff output, keyed
// by the path in their header; issue lines and the summary are left out.
func diffBlocks(stdout []byte) map[string][]string {
	out := map[string][]string{}
	var cur string
	lines := strings.Split(string(stdout), "\n")
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if p, ok := strings.CutPrefix(l, "--- "); ok && i+1 < len(lines) && strings.HasPrefix(lines[i+1], "+++ ") {
			cur = p
			i++
			continue
		}
		if cur != "" && l != "" && strings.ContainsRune(" +-@\\", rune(l[0])) {
			out[cur] = append(out[cur], l)
			continue
		}
		cur = ""
	}
	return out
}
