package redact

import (
	"context"
	"strings"
	"testing"

	"github.com/astr4liteEx/prosecheck/backend"
	"github.com/astr4liteEx/prosecheck/internal/testenv"
	"github.com/astr4liteEx/prosecheck/secrets"
)

func run(t *testing.T, text string, leaks []secrets.Leak, o Options) (string, []Change) {
	t.Helper()
	out, cs := plan([][]byte{[]byte(text)}, leaks, o)
	return string(out[0]), cs
}

func leak(text, secret, match, rule string) secrets.Leak {
	s := strings.Index(text, match)
	return secrets.Leak{Rule: rule, Start: s, End: s + len(match), Secret: secret}
}

// Only the secret inside a wider match is masked; an encoded one masks
// the whole span.
func TestSecretSpan(t *testing.T) {
	text := "Authorization: Basic YWRtaW46cGFzcw== ok\n"
	got, cs := run(t, text, []secrets.Leak{leak(text, "YWRtaW46cGFzcw==", "Authorization: Basic YWRtaW46cGFzcw==", "basic")}, Options{})
	if got != "Authorization: Basic [REDACTED:basic] ok\n" {
		t.Errorf("%q", got)
	}
	if len(cs) != 1 || cs[0].Line != 1 || cs[0].Column != 22 || cs[0].EndColumn != 37 || strings.Contains(cs[0].Was, "cGFz") {
		t.Errorf("%+v", cs)
	}
	l := leak(text, "admin:pass", "YWRtaW46cGFzcw==", "basic")
	l.Encoded = true
	if got, _ := run(t, text, []secrets.Leak{l}, Options{}); got != "Authorization: Basic [REDACTED:basic] ok\n" {
		t.Errorf("encoded: %q", got)
	}
}

func TestTerms(t *testing.T) {
	text := "ACME's portal (acme) and Acmeville, acme corp."
	got, _ := run(t, text, nil, Options{Terms: []Term{{Term: "Acme"}, {Term: "acme corp", Label: "the Client"}}})
	if got != "[CLIENT]'s portal ([CLIENT]) and Acmeville, the Client." {
		t.Errorf("%q", got)
	}
}

func TestHosts(t *testing.T) {
	text := "Hit 10.0.0.5:443 and 10.0.0.50, then web.acme.local and ACME.local. Also 10.0.1.7 in 10.0.1.0/24, not 10.0.2.7 or acme.localhost."
	got, _ := run(t, text, nil, Options{Hosts: []string{"10.0.0.5", "acme.local", "10.0.1.0/24"}})
	want := "Hit ip-1:443 and 10.0.0.50, then web.host-1 and host-1. Also ip-2 in net-1, not 10.0.2.7 or acme.localhost."
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

// A secret wins over a term; kept substrings (linked files) are never
// touched, except to mask a secret.
func TestOverlapAndKeep(t *testing.T) {
	text := "acme key acmeS3cr3tK3y99 and ![x](/home/me/acme/shot.png)"
	got, _ := run(t, text, []secrets.Leak{leak(text, "acmeS3cr3tK3y99", "acmeS3cr3tK3y99", "k")}, Options{
		Terms: []Term{{Term: "acme"}}, Keep: []string{"/home/me/acme/shot.png"},
	})
	if got != "[CLIENT] key [REDACTED:k] and ![x](/home/me/acme/shot.png)" {
		t.Errorf("%q", got)
	}
}

func TestRedactWithBackend(t *testing.T) {
	testenv.Backend(t, "betterleaks")
	b, err := backend.Find(secrets.Backend)
	if err != nil {
		t.Fatal(err)
	}
	key := "q7Rz2Xv9Lm4Tk8Wb3Np6Hd1Yc5Fj0Gs"
	out, cs, err := Redact(context.Background(), b, [][]byte{[]byte("clean\n"), []byte("api_key = \"" + key + "\"\n")}, Options{})
	if err != nil || string(out[0]) != "clean\n" || string(out[1]) != "api_key = \"[REDACTED:generic-api-key]\"\n" || len(cs) != 1 || cs[0].Input != 1 {
		t.Errorf("%q %+v %v", out, cs, err)
	}
}
