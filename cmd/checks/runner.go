package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/astr4liteEx/rpt/sdk"
	"go.yaml.in/yaml/v3"

	"github.com/astr4liteEx/checks/backend"
	"github.com/astr4liteEx/checks/doc"
	"github.com/astr4liteEx/checks/problems"
)

// flagSpec is one flag a check takes: --name, with a value when value is
// set (--name v or --name=v).
type flagSpec struct {
	name  string
	value bool
}

// commonFlags are the flags every check takes.
var commonFlags = []flagSpec{
	{"input", true}, {"name", true}, {"config", true},
	{"disable", true}, {"enable", true}, {"strict", false},
}

// Input formats.
const (
	inAuto     = "auto"
	inText     = "text"
	inMarkdown = "markdown"
	inRecords  = "records"
)

// runner is one check's run: its command line, settings and output.
type runner struct {
	check  check
	files  []string
	flags  map[string][]string // by name; a flag without a value holds ""
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
	out    *problems.Out
	cfg    config
	failed int // set by a reading error, malformed lines and the like: exit 1 at the end
	// notice writes a line for people: out.Notice, or in checks all a
	// buffer per check, printed in order once they're done.
	notice func(format string, args ...any)
	// scoped is set for one check of checks all: rule flags name rules
	// with the check (spell/SpellCheck), and only this check's apply.
	scoped bool
	src    *sources
}

// sources are the documents read, by path, for the terminal view's source
// lines, and the byte ranges in them the secrets check found: those are
// never shown.
type sources struct {
	mu    sync.Mutex
	docs  map[string]*doc.Doc
	masks map[string][][2]int
}

func (s *sources) add(ds ...*doc.Doc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range ds {
		if _, ok := s.docs[d.Path]; !ok {
			s.docs[d.Path] = d
		}
	}
}

// mask marks bytes [start, end) of the document at path as a secret.
func (s *sources) mask(path string, start, end int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.masks[path] = append(s.masks[path], [2]int{start, end})
}

// span is where line n of the document at path starts and ends (before
// its newline) in its text.
func (s *sources) span(path string, n int) (*doc.Doc, int, int, bool) {
	s.mu.Lock()
	d := s.docs[path]
	s.mu.Unlock()
	if d == nil || n < 1 {
		return nil, 0, 0, false
	}
	start := 0
	for range n - 1 {
		i := bytes.IndexByte(d.Text[start:], '\n')
		if i < 0 {
			return nil, 0, 0, false
		}
		start += i + 1
	}
	end := len(d.Text)
	if i := bytes.IndexByte(d.Text[start:], '\n'); i >= 0 {
		end = start + i
	}
	return d, start, end, true
}

// line is line n of the document at path, each secret byte shown as *.
func (s *sources) line(path string, n int) (string, bool) {
	d, start, end, ok := s.span(path, n)
	if !ok {
		return "", false
	}
	line := []byte(string(d.Text[start:end]))
	s.mu.Lock()
	for _, m := range s.masks[path] {
		for i := max(m[0], start); i < min(m[1], end); i++ {
			line[i-start] = '*'
		}
	}
	s.mu.Unlock()
	return strings.TrimSuffix(string(line), "\r"), true
}

// onSecret reports whether p points into a secret the secrets check found.
func (s *sources) onSecret(p sdk.Problem) bool {
	_, start, _, ok := s.span(p.Path, p.Line)
	if !ok || p.Column < 1 {
		return false
	}
	from := start + p.Column - 1
	to := from + 1
	if p.EndColumn >= p.Column {
		to = start + p.EndColumn
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range s.masks[p.Path] {
		if from < m[1] && m[0] < to {
			return true
		}
	}
	return false
}

func newRunner(c check, args []string, stdin io.Reader, stdout, stderr io.Writer) (*runner, error) {
	r := &runner{check: c, flags: map[string][]string{}, stdin: stdin, stdout: stdout, stderr: stderr}
	common := commonFlags
	if c.name == redactCmd.name {
		common = []flagSpec{{"name", true}, {"config", true}}
	}
	specs := append(slices.Clone(common), c.flags...)
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-" || !strings.HasPrefix(a, "-") {
			r.files = append(r.files, a)
			continue
		}
		if a == "--" {
			r.files = append(r.files, args[i+1:]...)
			break
		}
		name, val, hasVal := strings.Cut(strings.TrimPrefix(a, "--"), "=")
		j := slices.IndexFunc(specs, func(f flagSpec) bool { return f.name == name })
		if j < 0 || !strings.HasPrefix(a, "--") {
			return nil, fmt.Errorf("unknown flag %s", a)
		}
		switch {
		case !specs[j].value && hasVal:
			return nil, fmt.Errorf("--%s takes no value", name)
		case !specs[j].value:
			val = ""
		case !hasVal:
			if i+1 >= len(args) {
				return nil, fmt.Errorf("--%s needs a value", name)
			}
			i++
			val = args[i]
		}
		r.flags[name] = append(r.flags[name], val)
	}
	if in := r.get("input"); in != "" && !slices.Contains([]string{inAuto, inText, inMarkdown, inRecords}, in) {
		return nil, fmt.Errorf("--input %s: use auto, text, markdown or records", in)
	}
	r.out = problems.New(prog, prog, stdout, stderr)
	r.notice = r.out.Notice
	r.src = &sources{docs: map[string]*doc.Doc{}, masks: map[string][][2]int{}}
	r.out.Source = r.src.line
	return r, nil
}

// rules is a rule flag's values (--disable, --enable) for this check. In
// checks all they name the check (spell/SpellCheck), and the prefix is
// dropped.
func (r *runner) rules(flag string) []string {
	if !r.scoped {
		return r.all(flag)
	}
	var out []string
	for _, v := range r.all(flag) {
		if rest, ok := strings.CutPrefix(v, r.check.name+"/"); ok {
			out = append(out, rest)
		}
	}
	return out
}

func (r *runner) has(name string) bool     { return len(r.flags[name]) > 0 }
func (r *runner) all(name string) []string { return r.flags[name] }

// get is the flag's last value, or "".
func (r *runner) get(name string) string {
	if v := r.flags[name]; len(v) > 0 {
		return v[len(v)-1]
	}
	return ""
}

// load reads the settings. A non-negative code means stop with it.
func (r *runner) load() int {
	cfg, err := loadConfig(r.get("config"))
	if err != nil {
		return r.out.Fail("%v", err)
	}
	r.cfg = cfg
	r.out.Strict = r.has("strict") || cfg.Strict
	return -1
}

// backend finds the check's backend, warning when its version isn't the
// pinned one.
func (r *runner) backend(ctx context.Context) (*backend.Backend, error) {
	b, err := backend.Find(r.check.backend)
	if err != nil {
		return nil, err
	}
	if w := b.CheckVersion(ctx, versionArg(r.check.backend)); w != "" {
		r.notice("%s", w)
	}
	return b, nil
}

// start loads the settings and finds the backend. A non-negative code
// means stop with it.
func (r *runner) start(ctx context.Context) (*backend.Backend, int) {
	if code := r.load(); code >= 0 {
		return nil, code
	}
	b, err := r.backend(ctx)
	if err != nil {
		return nil, r.out.Fail("%v", err)
	}
	return b, -1
}

func versionArg(name string) string {
	if name == "betterleaks" {
		return "version"
	}
	return "--version"
}

// fail ends the run on err: a setting the check can't use names it; any
// other error is the check failing. Both exit 3.
func (r *runner) fail(err error) int {
	return r.out.Fail("%s", r.why(err))
}

// why is err for people: a setting the check can't use is named by its key.
func (r *runner) why(err error) string {
	if bad, ok := errors.AsType[*doc.Bad](err); ok {
		return fmt.Sprintf("settings: %s: %s", joinKey(r.check.name, bad.Key), bad.Problem)
	}
	return err.Error()
}

// finish reports the problems under the check's name (lint/MD033) and
// returns the exit code.
func (r *runner) finish(ps []sdk.Problem) int {
	for i := range ps {
		ps[i].Rule = r.check.name + "/" + ps[i].Rule
	}
	return r.report(ps)
}

// report reports problems whose rules are already named and returns the
// exit code.
func (r *runner) report(ps []sdk.Problem) int {
	for _, p := range ps {
		r.out.Add(p)
	}
	code := r.out.Flush()
	if code == problems.ExitOK && r.failed > 0 {
		return problems.ExitProblems
	}
	return code
}

// config is the settings file: one section per check, plus strict.
type config struct {
	Strict bool `yaml:"strict"`
	Lint   struct {
		Disable []string                  `yaml:"disable"`
		Enable  []string                  `yaml:"enable"`
		Options map[string]map[string]any `yaml:"options"`
	} `yaml:"lint"`
	Spell struct {
		Dialect string   `yaml:"dialect"`
		Disable []string `yaml:"disable"`
		Enable  []string `yaml:"enable"`
		Words   []string `yaml:"words"`
	} `yaml:"spell"`
	Style struct {
		Styles      []string `yaml:"styles"`
		Disable     []string `yaml:"disable"`
		Enable      []string `yaml:"enable"`
		Suggestions bool     `yaml:"suggestions"`
	} `yaml:"style"`
	Secrets struct {
		Disable  []string `yaml:"disable"`
		Allow    []allow  `yaml:"allow"`
		Evidence *bool    `yaml:"evidence"`
	} `yaml:"secrets"`
	Redact struct {
		Terms []term   `yaml:"terms"`
		Hosts []string `yaml:"hosts"`
	} `yaml:"redact"`
}

// allow accepts one known secret by its SHA-256.
type allow struct {
	SHA256 string `yaml:"sha256"`
	Note   string `yaml:"note"`
}

// configDir is $XDG_CONFIG_HOME/checks, else ~/.config/checks.
func configDir() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "checks")
}

// loadConfig reads the user's config.yaml, then extra (--config) over it:
// a key extra sets replaces the user's. Unknown keys are errors, so a typo
// never passes silently.
func loadConfig(extra string) (config, error) {
	var c config
	files := []string{filepath.Join(configDir(), "config.yaml")}
	if extra != "" {
		files = append(files, extra)
	}
	for i, f := range files {
		b, err := os.ReadFile(f)
		if errors.Is(err, os.ErrNotExist) && i == 0 {
			continue
		}
		if err != nil {
			return c, err
		}
		dec := yaml.NewDecoder(strings.NewReader(string(b)))
		dec.KnownFields(true)
		if err := dec.Decode(&c); err != nil && !errors.Is(err, io.EOF) {
			return c, fmt.Errorf("%s: %v", f, err)
		}
	}
	for _, a := range c.Secrets.Allow {
		if len(a.SHA256) != 64 || strings.Trim(a.SHA256, "0123456789abcdef") != "" {
			return c, fmt.Errorf("settings: secrets.allow: %q isn't a lowercase hex SHA-256", a.SHA256)
		}
	}
	return c, nil
}
