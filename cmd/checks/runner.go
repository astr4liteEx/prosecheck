package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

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
}

func newRunner(c check, args []string, stdin io.Reader, stdout, stderr io.Writer) (*runner, error) {
	r := &runner{check: c, flags: map[string][]string{}, stdin: stdin, stdout: stdout, stderr: stderr}
	specs := append(slices.Clone(commonFlags), c.flags...)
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
	return r, nil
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

// start loads the settings and finds the backend. A non-negative code
// means stop with it.
func (r *runner) start(ctx context.Context, name string) (*backend.Backend, int) {
	cfg, err := loadConfig(r.get("config"))
	if err != nil {
		return nil, r.out.Fail("%v", err)
	}
	r.cfg = cfg
	r.out.Strict = r.has("strict") || cfg.Strict
	b, err := backend.Find(name)
	if err != nil {
		return nil, r.out.Fail("%v", err)
	}
	if w := b.CheckVersion(ctx, versionArg(name)); w != "" {
		r.out.Notice("%s", w)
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
	if bad, ok := errors.AsType[*doc.Bad](err); ok {
		return r.out.Fail("settings: %s: %s", joinKey(r.check.name, bad.Key), bad.Problem)
	}
	return r.out.Fail("%v", err)
}

// finish reports the problems under the check's name (lint/MD033) and
// returns the exit code.
func (r *runner) finish(ps []sdk.Problem) int {
	for _, p := range ps {
		p.Rule = r.check.name + "/" + p.Rule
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
