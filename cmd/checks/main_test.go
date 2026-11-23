package main

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/astr4liteEx/rpt/sdk"

	"github.com/astr4liteEx/checks/internal/testenv"
	"github.com/astr4liteEx/checks/secrets"
)

// result is one run of the command.
type result struct {
	code           int
	stdout, stderr string
	problems       []sdk.Problem
}

// checks runs the command with stdin, in a fresh config folder.
func checks(t *testing.T, stdin string, args ...string) result {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	return again(t, stdin, args...)
}

// again runs it again, keeping the config folder.
func again(t *testing.T, stdin string, args ...string) result {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run(context.Background(), args, strings.NewReader(stdin), &out, &errOut)
	r := result{code: code, stdout: out.String(), stderr: errOut.String()}
	for l := range bytes.Lines(out.Bytes()) {
		var p sdk.Problem
		if json.Unmarshal(l, &p) == nil && p.Kind == sdk.KindProblem {
			r.problems = append(r.problems, p)
		}
	}
	return r
}

func (r result) has(rule string) *sdk.Problem {
	for i := range r.problems {
		if r.problems[i].Rule == rule {
			return &r.problems[i]
		}
	}
	return nil
}

func write(t *testing.T, name, text string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"bogus"}, {"lint", "--fix"}, {"spell", "--input", "pdf"}, {"spell", "--dialect", "fr", "-"}, {"setup", "x"}} {
		if r := checks(t, "", args...); r.code != 2 {
			t.Errorf("%v: exit %d, want 2: %s", args, r.code, r.stderr)
		}
	}
	r := checks(t, "", "lint", "--describe")
	var d describe
	if err := json.Unmarshal([]byte(r.stdout), &d); err != nil || r.code != 0 || d.Summary == "" || d.Roles[0] != "checker" || strings.Count(r.stdout, "\n") != 1 {
		t.Errorf("--describe: %q %v", r.stdout, err)
	}
	if r := checks(t, "", "version", "--json"); r.code != 0 || !strings.Contains(r.stdout, `"rumdl":"0.3.5"`) {
		t.Errorf("version: %s", r.stdout)
	}
}

func TestSpellText(t *testing.T) {
	testenv.Backend(t, "harper-cli")
	r := checks(t, "The client recieved a reset email at acme-web01.acme.local.\n", "spell")
	p := r.has("spell/SpellCheck")
	if r.code != 0 || p == nil || p.Path != "-" || p.Line != 1 || p.Column != 12 || p.EndColumn != 19 || p.Command != "checks" {
		t.Fatalf("exit %d, %+v\n%s", r.code, r.problems, r.stderr)
	}
	if len(r.problems) != 1 {
		t.Errorf("hostname flagged: %+v", r.problems)
	}
	if !strings.Contains(r.stderr, "checks: -:1:12: warning: ") {
		t.Errorf("stderr: %s", r.stderr)
	}
	// Markdown: code is skipped; --name labels stdin and says Markdown.
	r = checks(t, "Fine text.\n\n```\nrecieved\n```\n", "spell", "--name", "notes.md")
	if len(r.problems) != 0 {
		t.Errorf("code checked in Markdown: %+v", r.problems)
	}
	if r = checks(t, "Our recieved list.\n", "spell", "--word", "recieved"); len(r.problems) != 0 {
		t.Errorf("--word: %+v", r.problems)
	}
}

// A finding record read with --lines: its file is checked, its title too,
// problems carry its path and rev, and every record passes through.
func TestRecords(t *testing.T) {
	testenv.Backend(t, "harper-cli")
	file := write(t, "findings/F-001-x.md", "---\nid: F-001\ntitle: Weak pasword policy\nseverity: low\n---\n\n## Description\n\nThe portal accepts any pasword.\n")
	finding := `{"kind":"finding","id":"F-001","title":"Weak pasword policy","severity":"low","targets":[],"path":"findings/F-001-x.md","rev":"r1","lines":{"file":"` + file + `","keys":{"title":{"line":3,"column":1}}}}`
	scope := `{"kind":"scope","id":"S-1","host":"10.0.0.5","extra":"kept"}`
	r := checks(t, finding+"\n"+scope+"\n", "spell")
	if !strings.HasPrefix(r.stdout, finding+"\n"+scope+"\n") {
		t.Errorf("records not passed through first, byte for byte:\n%s", r.stdout)
	}
	lines := map[int]bool{}
	for _, p := range r.problems {
		if p.Path != "findings/F-001-x.md" || p.Rev != "r1" {
			t.Errorf("problem not on the record's path and rev: %+v", p)
		}
		lines[p.Line] = true
	}
	if !lines[3] || !lines[9] {
		t.Errorf("want the title (line 3) and body (line 9): %+v", r.problems)
	}

	// Without --lines there is no file: skipped, with a notice.
	r = checks(t, `{"kind":"finding","id":"F-002","title":"x","severity":"low","targets":[]}`+"\n", "spell")
	if r.code != 0 || !strings.Contains(r.stderr, "skipped F-002") {
		t.Errorf("exit %d: %s", r.code, r.stderr)
	}
	// A line that isn't a record: reported, dropped, exit 1.
	r = checks(t, scope+"\nnot json\n", "spell", "--input", "records")
	if r.code != 1 || !strings.Contains(r.stderr, "-:2: not a record") || !strings.Contains(r.stdout, scope) {
		t.Errorf("exit %d: %s", r.code, r.stderr)
	}
}

func TestLint(t *testing.T) {
	testenv.Backend(t, "rumdl")
	md := write(t, "a.md", "# Title\n\nSome text.  \n\n\nMore <b>bold</b>.\n")
	r := checks(t, "", "lint", md)
	if r.code != 0 || r.has("lint/MD012") == nil || r.has("lint/MD033") == nil || r.problems[0].Path != md {
		t.Errorf("exit %d: %+v\n%s", r.code, r.problems, r.stderr)
	}
	r = checks(t, "", "lint", "--disable", "MD033", "--strict", md)
	if r.code != 1 || r.has("lint/MD033") != nil {
		t.Errorf("--disable, --strict: exit %d %+v", r.code, r.problems)
	}
	r = checks(t, "", "lint", "--diff", md)
	if r.code != 0 || !strings.Contains(r.stdout, "--- a/"+md+"\n+++ b/"+md+"\n@@") {
		t.Errorf("--diff: %s", r.stdout)
	}
	if b, _ := os.ReadFile(md); !bytes.Contains(b, []byte("text.  \n")) {
		t.Errorf("--diff changed the file")
	}
	// An option rumdl doesn't have is a setting error.
	cfg := write(t, "c.yaml", "lint:\n  options:\n    MD007: {indnet: 4}\n")
	if r = checks(t, "", "lint", "--config", cfg, md); r.code != 3 || !strings.Contains(r.stderr, "settings: lint.options.MD007.indnet") {
		t.Errorf("bad option: exit %d %s", r.code, r.stderr)
	}
}

func TestStyleText(t *testing.T) {
	testenv.Backend(t, "vale")
	r := checks(t, "During the pen test, click here for details.\n", "style", "--input", "text")
	if r.code != 0 || r.has("style/rpt.Terms") == nil {
		t.Errorf("exit %d: %+v\n%s", r.code, r.problems, r.stderr)
	}
	if r = checks(t, "x\n", "style", "--disable", "rpt.Nope"); r.code != 3 || !strings.Contains(r.stderr, "settings: style.disable: not a rule of the styles in use: rpt.Nope") {
		t.Errorf("unknown rule: exit %d %s", r.code, r.stderr)
	}
	if r = checks(t, "x\n", "style", "--style", "Acme"); r.code != 3 || !strings.Contains(r.stderr, "no style Acme") {
		t.Errorf("missing style: exit %d %s", r.code, r.stderr)
	}
}

func TestSecrets(t *testing.T) {
	testenv.Backend(t, "betterleaks")
	const key = "q7Rz2Xv9Lm4Tk8Wb3Np6Hd1Yc5Fj0Gs"
	text := "The log held api_key = \"" + key + "\".\nAnother line <!-- gitleaks:allow -->\n"
	r := checks(t, text, "secrets")
	p := r.has("secrets/generic-api-key")
	if r.code != 1 || p == nil || p.Level != sdk.Error || p.Line != 1 || r.has("secrets/inlineAllow") == nil {
		t.Fatalf("exit %d: %+v\n%s", r.code, r.problems, r.stderr)
	}
	if strings.Contains(r.stdout+r.stderr, key) {
		t.Errorf("printed the secret")
	}
	r = again(t, text, "secrets", "--hash")
	if r.code != 0 || !strings.HasPrefix(r.stdout, secrets.Hash(key)+"  -:1:") || strings.Contains(r.stdout, key) {
		t.Errorf("--hash: %s", r.stdout)
	}
	os.MkdirAll(configDir(), 0o755)
	os.WriteFile(filepath.Join(configDir(), "config.yaml"), []byte("secrets:\n  allow:\n    - {sha256: "+secrets.Hash(key)+", note: test key}\n  disable: [inlineAllow]\n"), 0o644)
	if r = again(t, text, "secrets"); r.code != 0 || len(r.problems) != 0 || !strings.Contains(r.stderr, "1 secret allowed") {
		t.Errorf("allowed: exit %d %+v %s", r.code, r.problems, r.stderr)
	}
	if r = checks(t, text, "secrets", "--disable", "generic-api-kee"); r.code != 3 || !strings.Contains(r.stderr, "settings: secrets.disable: no secret rule generic-api-kee") {
		t.Errorf("unknown rule: exit %d %s", r.code, r.stderr)
	}
}

// Text evidence named by evidence records is scanned; images aren't.
func TestSecretsEvidence(t *testing.T) {
	testenv.Backend(t, "betterleaks")
	file := write(t, "findings/F-001.md", "---\nid: F-001\ntitle: x\nseverity: low\n---\n\n## Description\n\nSee the capture.\n")
	capture := write(t, "findings/evidence/cap.txt", "Administrator:500:aad3b435b51404eeaad3b435b51404ee:8846f7eaee8fb117ad06bdd830b7586c:::\n")
	img := write(t, "findings/evidence/shot.png", "\x89PNG\r\n\x1a\n\x00\x00")
	recs := `{"kind":"finding","id":"F-001","title":"x","severity":"low","targets":[],"path":"findings/F-001.md","lines":{"file":"` + file + `"}}
{"kind":"evidence","finding":"F-001","ref":"evidence/cap.txt","path":"findings/evidence/cap.txt","file":"` + capture + `","exists":true,"media_type":"text/plain"}
{"kind":"evidence","finding":"F-001","ref":"evidence/shot.png","path":"findings/evidence/shot.png","file":"` + img + `","exists":true,"media_type":"image/png","image":true}
`
	r := checks(t, recs, "secrets")
	p := r.has("secrets/ntlm-hash")
	if r.code != 1 || p == nil || p.Path != "findings/evidence/cap.txt" || !strings.Contains(r.stderr, "1 image not scanned") {
		t.Errorf("exit %d: %+v\n%s", r.code, r.problems, r.stderr)
	}
	if r = checks(t, recs, "secrets", "--no-evidence"); r.has("secrets/ntlm-hash") != nil {
		t.Errorf("--no-evidence scanned evidence")
	}
}

func TestBadConfig(t *testing.T) {
	cfg := write(t, "c.yaml", "spel:\n  words: [x]\n")
	if r := checks(t, "x\n", "spell", "--config", cfg); r.code != 3 || !strings.Contains(r.stderr, "field spel not found") {
		t.Errorf("exit %d: %s", r.code, r.stderr)
	}
}
