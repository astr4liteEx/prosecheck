package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/astr4liteEx/report/sdk"

	"github.com/astr4liteEx/prosecheck/backend"
	"github.com/astr4liteEx/prosecheck/doc"
	"github.com/astr4liteEx/prosecheck/lint"
	"github.com/astr4liteEx/prosecheck/problems"
	runnerpkg "github.com/astr4liteEx/prosecheck/runner"
	"github.com/astr4liteEx/prosecheck/secrets"
	"github.com/astr4liteEx/prosecheck/spell"
	"github.com/astr4liteEx/prosecheck/style"
)

var (
	lintFlags    = []flagSpec{{"diff", false}}
	spellFlags   = []flagSpec{{"dialect", true}, {"word", true}, {"words", true}}
	styleFlags   = []flagSpec{{"style", true}, {"all", false}}
	secretsFlags = []flagSpec{{"hash", false}, {"no-evidence", false}}
	allFlags     = []flagSpec{{"only", true}, {"skip", true}, {"dialect", true}, {"word", true}, {"words", true}, {"style", true}, {"no-evidence", false}}
)

// checkFunc runs one check on input already read and returns its problems,
// rules unprefixed (MD033).
type checkFunc func(ctx context.Context, r *runner, b *backend.Backend, in *input) ([]sdk.Problem, error)

// runCheck is a check command: settings, backend, input, check, report.
func runCheck(ctx context.Context, r *runner) int {
	if code := r.validate(); code >= 0 {
		return code
	}
	run, code := r.start(ctx)
	if code >= 0 {
		return code
	}
	in, code := r.read(true)
	if code >= 0 {
		return code
	}
	ps, err := r.check.check(ctx, r, run.Backend, in)
	if err != nil {
		return r.fail(err)
	}
	return r.finish(run, ps)
}

// validate checks the flags that need more than parsing; a non-negative
// code means stop with it.
func (r *runner) validate() int {
	if d := r.get("dialect"); d != "" && !slices.Contains(spell.Dialects, d) {
		r.out.Notice("--dialect %s: use one of %s\nusage: %s", d, strings.Join(spell.Dialects, ", "), r.check.usage)
		return problems.ExitUsage
	}
	return -1
}

// runLint lints, or with --diff prints the fixes rumdl would make as one
// unified diff and exits 0.
func runLint(ctx context.Context, r *runner) int {
	if !r.has("diff") {
		return runCheck(ctx, r)
	}
	run, code := r.start(ctx)
	if code >= 0 {
		return code
	}
	in, code := r.read(false)
	if code >= 0 {
		return code
	}
	ds, err := lint.Diff(ctx, run.Backend, in.docs, lintOptions(r))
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

func lintOptions(r *runner) lint.Options {
	return lint.Options{
		Disable: append(slices.Clone(r.cfg.Lint.Disable), r.rules("disable")...),
		Enable:  append(slices.Clone(r.cfg.Lint.Enable), r.rules("enable")...),
		Options: r.cfg.Lint.Options,
	}
}

// checkLint lints the documents as Markdown.
func checkLint(ctx context.Context, r *runner, b *backend.Backend, in *input) ([]sdk.Problem, error) {
	return lint.Check(ctx, b, in.docs, lintOptions(r))
}

// checkSpell checks spelling and grammar.
func checkSpell(ctx context.Context, r *runner, b *backend.Backend, in *input) ([]sdk.Problem, error) {
	dialect := r.get("dialect")
	if dialect == "" {
		dialect = r.cfg.Spell.Dialect
	}
	words := append(slices.Clone(r.cfg.Spell.Words), r.all("word")...)
	for _, f := range r.all("words") {
		data, err := os.ReadFile(f)
		if err != nil {
			return nil, fmt.Errorf("--words: %w", err)
		}
		words = append(words, strings.Split(string(data), "\n")...)
	}
	return spell.Check(ctx, b, in.docs, spell.Options{
		Dialect: dialect,
		Disable: append(slices.Clone(r.cfg.Spell.Disable), r.rules("disable")...),
		Enable:  append(slices.Clone(r.cfg.Spell.Enable), r.rules("enable")...),
		Words:   words,
	})
}

// checkStyle checks wording and house style. --style replaces the
// settings' list of styles.
func checkStyle(ctx context.Context, r *runner, b *backend.Backend, in *input) ([]sdk.Problem, error) {
	opts := style.Options{
		Styles:      r.cfg.Style.Styles,
		Dir:         filepath.Join(configDir(), "styles"),
		Disable:     append(slices.Clone(r.cfg.Style.Disable), r.rules("disable")...),
		Enable:      append(slices.Clone(r.cfg.Style.Enable), r.rules("enable")...),
		Suggestions: r.has("all") || r.cfg.Style.Suggestions,
	}
	if r.has("style") {
		opts.Styles = r.all("style")
	}
	notice, err := style.CheckStyles(opts)
	if err != nil {
		return nil, err
	}
	if notice != "" {
		r.notice("%s", notice)
	}
	return style.Check(ctx, b, in.docs, opts)
}

// secretsRun is one secrets scan: the documents scanned (evidence
// included), what betterleaks matched, and the problems found besides.
type secretsRun struct {
	docs  []*doc.Doc
	leaks []secrets.Leak
	found []sdk.Problem
	off   func(rule string) bool
}

// scanSecrets scans the documents and, in records mode, the text evidence
// the evidence records name, unless --no-evidence or evidence: false.
func scanSecrets(ctx context.Context, r *runner, b *backend.Backend, in *input) (*secretsRun, error) {
	disable := append(slices.Clone(r.cfg.Secrets.Disable), r.rules("disable")...)
	enable := r.rules("enable")
	short := func(s string) string { return strings.TrimPrefix(s, "secrets/") }
	has := func(list []string, rule string) bool {
		return slices.ContainsFunc(list, func(s string) bool { return short(s) == short(rule) })
	}
	run := &secretsRun{docs: slices.Clone(in.docs), off: func(rule string) bool { return has(disable, rule) && !has(enable, rule) }}
	var backendOff []string
	for _, rule := range disable {
		rule = short(rule)
		if run.off(rule) && !secrets.IsOwnRule(rule) && !slices.Contains(backendOff, rule) {
			backendOff = append(backendOff, rule)
		}
	}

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
		run.docs = append(run.docs, ev.Docs...)
		r.src.add(ev.Docs...)
		for _, l := range ev.TooLarge {
			run.found = append(run.found, sdk.Problem{
				Path: l.Path, Rule: "evidenceTooLarge", Level: sdk.Warning,
				Message: fmt.Sprintf("not scanned: %d MiB, over the %d MiB limit; check it by hand", l.Size>>20, secrets.MaxEvidence>>20),
			})
		}
		if ev.Images > 0 {
			r.notice("%s not scanned (prosecheck reads text, not images)", plural(ev.Images, "image"))
		}
	}

	var texts [][]byte
	for _, d := range run.docs {
		texts = append(texts, d.Text)
	}
	ls, err := secrets.Scan(ctx, b, texts, backendOff)
	if u, ok := errors.AsType[*secrets.UnknownRules](err); ok {
		return nil, &doc.Bad{Key: []string{"disable"}, Problem: "no secret rule " + strings.Join(u.IDs, ", ")}
	}
	// Every match is masked in what the terminal shows, allowed ones too:
	// allowing a value accepts it in the report, not on screen.
	for _, l := range ls {
		r.src.mask(run.docs[l.Input].Path, l.Start, l.End)
	}
	run.leaks = ls
	return run, err
}

// runSecrets finds secrets, or with --hash prints each one's SHA-256 for
// the allow list and exits 0.
func runSecrets(ctx context.Context, r *runner) int {
	if !r.has("hash") {
		return runCheck(ctx, r)
	}
	started, code := r.start(ctx)
	if code >= 0 {
		return code
	}
	in, code := r.read(false)
	if code >= 0 {
		return code
	}
	run, err := scanSecrets(ctx, r, started.Backend, in)
	if err != nil {
		return r.fail(err)
	}
	ls, docs := run.leaks, run.docs
	slices.SortStableFunc(ls, func(a, b secrets.Leak) int { return strings.Compare(docs[a.Input].Path, docs[b.Input].Path) })
	for _, l := range ls {
		fmt.Fprintf(r.stdout, "%s  %s:%d:%d  %s  %s\n", secrets.Hash(l.Secret), docs[l.Input].Path, l.Line, l.Column, l.Rule, secrets.Preview(l.Secret))
	}
	return problems.ExitOK
}

// checkSecrets finds secrets. Every secret is an error; a value in
// secrets.allow (by SHA-256) is accepted. No secret is ever printed.
func checkSecrets(ctx context.Context, r *runner, b *backend.Backend, in *input) ([]sdk.Problem, error) {
	run, err := scanSecrets(ctx, r, b, in)
	if err != nil {
		return nil, err
	}
	allowed := map[string]bool{}
	for _, a := range r.cfg.Secrets.Allow {
		allowed[a.SHA256] = true
	}
	found, nAllowed := run.found, 0
	for _, l := range run.leaks {
		if allowed[secrets.Hash(l.Secret)] {
			nAllowed++
			continue
		}
		d := run.docs[l.Input]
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
	for _, d := range run.docs {
		for _, at := range secrets.AllowMarkers(d.Text) {
			line, col := secrets.LineCol(d.Text, at)
			found = append(found, sdk.Problem{
				Path: d.Path, Line: line, Column: col, Rule: "inlineAllow", Level: sdk.Warning, Rev: d.Rev,
				Message: "an allow comment has no effect; accept a value with secrets.allow (prosecheck secrets --hash prints its hash)",
			})
		}
	}
	var kept []sdk.Problem
	for _, p := range found {
		if !run.off(p.Rule) {
			kept = append(kept, p)
		}
	}
	if nAllowed > 0 {
		r.notice("%s allowed by the settings", plural(nAllowed, "secret"))
	}
	return kept, nil
}

// runAll runs every check (or those --only and --skip leave) on the input,
// read once, in parallel. Their reports come out in the checks' fixed
// order: notices, then problems, rules named with their check. A check
// that can't run doesn't stop the others; the exit code is the worst: 3
// over 1 over 0.
func runAll(ctx context.Context, r *runner) int {
	var names []string
	for _, c := range cmds {
		names = append(names, c.name)
	}
	list := func(flag string) ([]string, bool) {
		var out []string
		for _, v := range r.all(flag) {
			for n := range strings.SplitSeq(v, ",") {
				if n = strings.TrimSpace(n); n != "" {
					if !slices.Contains(names, n) {
						r.out.Notice("--%s %s: not a check; use %s\nusage: %s", flag, n, strings.Join(names, ", "), r.check.usage)
						return nil, false
					}
					out = append(out, n)
				}
			}
		}
		return out, true
	}
	only, ok1 := list("only")
	skip, ok2 := list("skip")
	if !ok1 || !ok2 {
		return problems.ExitUsage
	}
	for _, flag := range []string{"disable", "enable"} {
		for _, v := range r.all(flag) {
			c, _, ok := strings.Cut(v, "/")
			if !ok || !slices.Contains(names, c) {
				r.out.Notice("--%s %s: name the check too, as in spell/SpellCheck or lint/MD033\nusage: %s", flag, v, r.check.usage)
				return problems.ExitUsage
			}
		}
	}
	if code := r.validate(); code >= 0 {
		return code
	}
	if code := r.load(); code >= 0 {
		return code
	}
	in, code := r.read(true)
	if code >= 0 {
		return code
	}

	type result struct {
		name    string
		notices []string
		run     *runnerpkg.Run
		ps      []sdk.Problem
		failed  string
	}
	var results []*result
	var wg sync.WaitGroup
	for _, c := range cmds {
		if (len(only) > 0 && !slices.Contains(only, c.name)) || slices.Contains(skip, c.name) {
			continue
		}
		res := &result{name: c.name}
		results = append(results, res)
		sub := *r
		sub.check, sub.scoped = c, true
		sub.notice = func(format string, args ...any) { res.notices = append(res.notices, fmt.Sprintf(format, args...)) }
		wg.Go(func() {
			run, err := runnerpkg.Begin(ctx, runnerpkg.Check{Name: c.name, Backend: c.backend}, sub.notice)
			if err == nil {
				res.run = run
				res.ps, err = c.check(ctx, &sub, run.Backend, in)
			}
			if err != nil {
				res.failed = sub.why(err)
			}
		})
	}
	wg.Wait()

	failed := false
	for _, res := range results {
		for _, n := range res.notices {
			r.out.Notice("%s: %s", res.name, n)
		}
		if res.failed != "" {
			r.out.Notice("%s: couldn't check: %s", res.name, res.failed)
			failed = true
		}
	}
	// A spelling or style problem on a secret is about the secret (Harper
	// would echo it in "Did you mean to spell ..."): the secrets problem
	// covers it, so it's dropped.
	var ps []sdk.Problem
	dropped := 0
	for _, res := range results {
		if res.run == nil {
			continue
		}
		for _, p := range res.run.Name(res.ps) {
			if (res.name == "spell" || res.name == "style") && r.src.onSecret(p) {
				dropped++
				continue
			}
			ps = append(ps, p)
		}
	}
	if dropped > 0 {
		r.out.Notice("%s on secrets left out", plural(dropped, "spelling or style problem"))
	}
	code = r.report(ps)
	if failed {
		return problems.ExitFailed
	}
	return code
}
