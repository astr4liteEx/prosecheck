package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/astr4liteEx/report/sdk"
	"go.yaml.in/yaml/v3"

	"github.com/astr4liteEx/prosecheck/backend"
	"github.com/astr4liteEx/prosecheck/problems"
	"github.com/astr4liteEx/prosecheck/redact"
	runnerpkg "github.com/astr4liteEx/prosecheck/runner"
	"github.com/astr4liteEx/prosecheck/secrets"
)

var redactFlags = []flagSpec{{"term", true}, {"terms", true}, {"host", true}, {"dry-run", false}}

// redactCmd masks a text. It isn't a check: its output is the text.
var redactCmd = check{
	name:    "redact",
	summary: "Mask secrets, and client terms and hosts, in a text",
	use:     "redact [<file>]",
	usage:   "prosecheck redact [<file>] [--term <t>]... [--terms <file>]... [--host <h>]... [--dry-run] [--name <path>] [--config <file>]",
	flags:   redactFlags,
	run:     runRedact,
	backend: secrets.Backend,
}

// term is one redact.terms entry: a string, or {term, label}.
type term redact.Term

func (t *term) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		t.Term = n.Value
		return nil
	}
	var v struct {
		Term  string `yaml:"term"`
		Label string `yaml:"label"`
	}
	if err := n.Decode(&v); err != nil {
		return err
	}
	if v.Term == "" {
		return errors.New("a term entry needs term")
	}
	t.Term, t.Label = v.Term, v.Label
	return nil
}

// runRedact writes the input, one file or stdin, with secrets masked as
// [REDACTED:<rule>], and the terms and hosts asked for replaced, to stdout.
// --dry-run reports each change as a problem instead, the secret shown
// only as a masked preview. The input is read as text, whatever it holds.
func runRedact(ctx context.Context, r *runner) int {
	if len(r.files) > 1 {
		r.out.Notice("redact takes one file; it writes the masked text to stdout\nusage: %s", r.check.usage)
		return problems.ExitUsage
	}
	run, code := r.start(ctx)
	if code >= 0 {
		return code
	}
	o := redact.Options{Hosts: append(append([]string{}, r.cfg.Redact.Hosts...), r.all("host")...)}
	for _, t := range r.cfg.Redact.Terms {
		o.Terms = append(o.Terms, redact.Term(t))
	}
	for _, t := range r.all("term") {
		o.Terms = append(o.Terms, redact.Term{Term: t})
	}
	for _, f := range r.all("terms") {
		data, err := os.ReadFile(f)
		if err != nil {
			return r.out.Fail("--terms: %v", err)
		}
		for l := range strings.Lines(string(data)) {
			if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
				o.Terms = append(o.Terms, redact.Term{Term: l})
			}
		}
	}

	name, src := "-", r.stdin
	if len(r.files) == 1 && r.files[0] != "-" {
		name = r.files[0]
	} else if n := r.get("name"); n != "" {
		name = n
	}
	limit := runnerpkg.NewLimit(r.maxInput())
	var text []byte
	var err error
	if len(r.files) == 1 && r.files[0] != "-" {
		text, err = limit.ReadFile(r.files[0])
	} else {
		text, err = limit.ReadAll(src, name)
	}
	if err != nil {
		return r.out.Fail("%v", err)
	}
	return redactText(ctx, r, run.Backend, name, text, o)
}

func redactText(ctx context.Context, r *runner, b *backend.Backend, name string, text []byte, o redact.Options) int {
	out, cs, err := redact.Redact(ctx, b, [][]byte{text}, o)
	if err != nil {
		return r.fail(err)
	}
	if r.has("dry-run") {
		for _, c := range cs {
			r.out.Add(sdk.Problem{Path: name, Line: c.Line, Column: c.Column, EndColumn: c.EndColumn, Level: sdk.Warning, Rule: "redact/" + changeRule(c), Message: fmt.Sprintf("would replace %s with %s", c.Was, c.With)})
		}
		r.notice("%s", summary(cs))
		return r.out.Flush()
	}
	if _, err := r.stdout.Write(out[0]); err != nil {
		return r.out.Fail("writing output: %v", err)
	}
	r.notice("%s", summary(cs))
	return problems.ExitOK
}

// changeRule names a change in --dry-run: the secret's rule, term or host.
func changeRule(c redact.Change) string {
	if c.Kind == redact.KindSecret {
		return c.Rule
	}
	return c.Kind
}

// summary counts the changes by kind: "masked 2 secrets, 1 term".
func summary(cs []redact.Change) string {
	n := map[string]int{}
	for _, c := range cs {
		n[c.Kind]++
	}
	if len(cs) == 0 {
		return "nothing to mask"
	}
	var parts []string
	for _, k := range []string{redact.KindSecret, redact.KindTerm, redact.KindHost} {
		if n[k] > 0 {
			parts = append(parts, plural(n[k], k))
		}
	}
	return "masked " + strings.Join(parts, ", ")
}
