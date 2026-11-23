package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/astr4liteEx/rpt/sdk"

	"github.com/astr4liteEx/checks/doc"
	"github.com/astr4liteEx/checks/lint"
	"github.com/astr4liteEx/checks/problems"
	"github.com/astr4liteEx/checks/secrets"
	"github.com/astr4liteEx/checks/spell"
	"github.com/astr4liteEx/checks/style"
)

var (
	lintFlags    = []flagSpec{{"diff", false}}
	spellFlags   = []flagSpec{{"dialect", true}, {"word", true}, {"words", true}}
	styleFlags   = []flagSpec{{"style", true}, {"all", false}}
	secretsFlags = []flagSpec{{"hash", false}, {"no-evidence", false}}
)

// runLint lints the documents as Markdown, or with --diff prints the fixes
// rumdl would make as one unified diff and exits 0.
func runLint(ctx context.Context, r *runner) int {
	b, code := r.start(ctx, lint.Backend)
	if code >= 0 {
		return code
	}
	diff := r.has("diff")
	in, code := r.read(!diff)
	if code >= 0 {
		return code
	}
	opts := lint.Options{
		Disable: append(slices.Clone(r.cfg.Lint.Disable), r.all("disable")...),
		Enable:  append(slices.Clone(r.cfg.Lint.Enable), r.all("enable")...),
		Options: r.cfg.Lint.Options,
	}
	if diff {
		ds, err := lint.Diff(ctx, b, in.docs, opts)
		if err != nil {
			return r.fail(err)
		}
		for _, d := range ds {
			fmt.Fprintf(r.stdout, "--- a/%s\n+++ b/%s\n%s\n", d.Path, d.Path, strings.Join(d.Lines, "\n"))
		}
		if len(ds) == 0 {
			r.out.Notice("no fixes to propose")
		}
		return problems.ExitOK
	}
	ps, err := lint.Check(ctx, b, in.docs, opts)
	if err != nil {
		return r.fail(err)
	}
	return r.finish(ps)
}

// runSpell checks spelling and grammar.
func runSpell(ctx context.Context, r *runner) int {
	dialect := r.get("dialect")
	if dialect != "" && !slices.Contains(spell.Dialects, dialect) {
		r.out.Notice("--dialect %s: use one of %s\nusage: %s", dialect, strings.Join(spell.Dialects, ", "), r.check.usage)
		return problems.ExitUsage
	}
	b, code := r.start(ctx, spell.Backend)
	if code >= 0 {
		return code
	}
	if dialect == "" {
		dialect = r.cfg.Spell.Dialect
	}
	words := append(slices.Clone(r.cfg.Spell.Words), r.all("word")...)
	for _, f := range r.all("words") {
		data, err := os.ReadFile(f)
		if err != nil {
			return r.out.Fail("--words: %v", err)
		}
		words = append(words, strings.Split(string(data), "\n")...)
	}
	in, code := r.read(true)
	if code >= 0 {
		return code
	}
	ps, err := spell.Check(ctx, b, in.docs, spell.Options{
		Dialect: dialect,
		Disable: append(slices.Clone(r.cfg.Spell.Disable), r.all("disable")...),
		Enable:  append(slices.Clone(r.cfg.Spell.Enable), r.all("enable")...),
		Words:   words,
	})
	if err != nil {
		return r.fail(err)
	}
	return r.finish(ps)
}

// runStyle checks wording and house style. --style replaces the settings'
// list of styles.
func runStyle(ctx context.Context, r *runner) int {
	b, code := r.start(ctx, style.Backend)
	if code >= 0 {
		return code
	}
	opts := style.Options{
		Styles:      r.cfg.Style.Styles,
		Dir:         filepath.Join(configDir(), "styles"),
		Disable:     append(slices.Clone(r.cfg.Style.Disable), r.all("disable")...),
		Enable:      append(slices.Clone(r.cfg.Style.Enable), r.all("enable")...),
		Suggestions: r.has("all") || r.cfg.Style.Suggestions,
	}
	if r.has("style") {
		opts.Styles = r.all("style")
	}
	notice, err := style.CheckStyles(opts)
	if err != nil {
		return r.fail(err)
	}
	if notice != "" {
		r.out.Notice("%s", notice)
	}
	in, code := r.read(true)
	if code >= 0 {
		return code
	}
	ps, err := style.Check(ctx, b, in.docs, opts)
	if err != nil {
		return r.fail(err)
	}
	return r.finish(ps)
}

// secretsOwn are the secrets check's own rules, as opposed to betterleaks'.
var secretsOwn = []string{"inlineAllow", "evidenceTooLarge"}

// runSecrets finds secrets. In records mode it also scans the text
// evidence the evidence records name, unless --no-evidence or evidence:
// false. Every secret is an error; a value in secrets.allow (by SHA-256)
// is accepted. --hash prints each secret's hash instead, for the allow
// list, and exits 0. No secret is ever printed.
func runSecrets(ctx context.Context, r *runner) int {
	b, code := r.start(ctx, secrets.Backend)
	if code >= 0 {
		return code
	}
	hash := r.has("hash")
	in, code := r.read(!hash)
	if code >= 0 {
		return code
	}
	disable := append(slices.Clone(r.cfg.Secrets.Disable), r.all("disable")...)
	enable := r.all("enable")
	off := func(rule string) bool {
		short := func(s string) string { return strings.TrimPrefix(s, "secrets/") }
		has := func(list []string) bool {
			return slices.ContainsFunc(list, func(s string) bool { return short(s) == short(rule) })
		}
		return has(disable) && !has(enable)
	}
	var backendOff []string
	for _, rule := range disable {
		rule = strings.TrimPrefix(rule, "secrets/")
		if off(rule) && !slices.Contains(secretsOwn, rule) && !slices.Contains(backendOff, rule) {
			backendOff = append(backendOff, rule)
		}
	}

	docs := slices.Clone(in.docs)
	var found []sdk.Problem
	if in.records && !r.has("no-evidence") && (r.cfg.Secrets.Evidence == nil || *r.cfg.Secrets.Evidence) {
		rel := map[string]string{}
		for _, e := range in.evidence {
			if e.Path != "" {
				rel[e.File] = e.Path
			}
		}
		ev := secrets.EvidenceDocs(in.evidence, func(abs string) string {
			if p, ok := rel[abs]; ok {
				return p
			}
			return abs
		})
		docs = append(docs, ev.Docs...)
		for _, l := range ev.TooLarge {
			found = append(found, sdk.Problem{
				Path: l.Path, Rule: "evidenceTooLarge", Level: sdk.Warning,
				Message: fmt.Sprintf("not scanned: %d MiB, over the %d MiB limit; check it by hand", l.Size>>20, secrets.MaxEvidence>>20),
			})
		}
		if ev.Images > 0 {
			r.out.Notice("%s not scanned (checks reads text, not images)", plural(ev.Images, "image"))
		}
	}

	var texts [][]byte
	for _, d := range docs {
		texts = append(texts, d.Text)
	}
	ls, err := secrets.Scan(ctx, b, texts, backendOff)
	if u, ok := errors.AsType[*secrets.UnknownRules](err); ok {
		return r.fail(&doc.Bad{Key: []string{"disable"}, Problem: "no secret rule " + strings.Join(u.IDs, ", ")})
	}
	if err != nil {
		return r.fail(err)
	}

	if hash {
		slices.SortStableFunc(ls, func(a, b secrets.Leak) int { return strings.Compare(docs[a.Input].Path, docs[b.Input].Path) })
		for _, l := range ls {
			fmt.Fprintf(r.stdout, "%s  %s:%d:%d  %s  %s\n", secrets.Hash(l.Secret), docs[l.Input].Path, l.Line, l.Column, l.Rule, secrets.Preview(l.Secret))
		}
		return problems.ExitOK
	}

	allowed := map[string]bool{}
	for _, a := range r.cfg.Secrets.Allow {
		allowed[a.SHA256] = true
	}
	nAllowed := 0
	for _, l := range ls {
		if allowed[secrets.Hash(l.Secret)] {
			nAllowed++
			continue
		}
		d := docs[l.Input]
		msg := fmt.Sprintf("possible secret (%s): %s", l.Rule, secrets.Preview(l.Secret))
		if l.Encoded {
			msg += ", encoded"
		}
		if len(l.Others) > 0 {
			msg += "; also matched " + strings.Join(l.Others, ", ")
		}
		p := sdk.Problem{Path: d.Path, Line: l.Line, Column: l.Column, Rule: l.Rule, Level: sdk.Error, Message: msg, Rev: d.Rev}
		if l.EndLine == l.Line {
			p.EndColumn = l.EndColumn
		}
		found = append(found, p)
	}
	for _, d := range docs {
		for _, at := range secrets.AllowMarkers(d.Text) {
			line, col := secrets.LineCol(d.Text, at)
			found = append(found, sdk.Problem{
				Path: d.Path, Line: line, Column: col, Rule: "inlineAllow", Level: sdk.Warning, Rev: d.Rev,
				Message: "an allow comment has no effect; accept a value with secrets.allow (checks secrets --hash prints its hash)",
			})
		}
	}
	var kept []sdk.Problem
	for _, p := range found {
		if !off(p.Rule) {
			kept = append(kept, p)
		}
	}
	if nAllowed > 0 {
		r.out.Notice("%s allowed by the settings", plural(nAllowed, "secret"))
	}
	return r.finish(kept)
}
