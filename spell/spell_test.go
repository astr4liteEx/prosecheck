package spell

import (
	"strings"
	"testing"
)

func TestIgnoredRules(t *testing.T) {
	c := Options{Disable: []string{"spell/AnA", "SpellCheck"}, Enable: []string{"UseTitleCase", "spell/SpellCheck"}}
	if got := strings.Join(Ignored(c), ","); got != "AnA,SentenceCapitalization" {
		t.Errorf("ignored = %s", got)
	}
}

func TestWordList(t *testing.T) {
	got := WordList([]string{"  acme ", "nmap", ""}, []string{"# not a comment for us", "web01"})
	lines := strings.Split(strings.TrimSpace(got), "\n")
	for _, l := range lines {
		if strings.HasPrefix(l, "#") || l != strings.TrimSpace(l) || l == "" {
			t.Errorf("bad entry %q", l)
		}
	}
	for _, want := range []string{"acme", "web01", "ffuf"} {
		if !strings.Contains(got, "\n"+want+"\n") {
			t.Errorf("no %s", want)
		}
	}
	if strings.Count(got, "\nnmap\n") != 1 {
		t.Errorf("nmap twice")
	}
}

// The shipped list follows its own rules: lowercase single tokens.
func TestShippedWords(t *testing.T) {
	for l := range strings.Lines(shippedWords) {
		w := strings.TrimSpace(l)
		if w == "" || strings.HasPrefix(w, "#") {
			continue
		}
		if w != strings.ToLower(w) || strings.ContainsAny(w, " \t") || w != strings.TrimRight(l, "\n") {
			t.Errorf("entry %q: lowercase, one token, no spaces", l)
		}
	}
}

func TestSuggestions(t *testing.T) {
	got := suggestions([]string{"Replace with: “receive”", "Remove error", "Replace with: “very rare”"})
	if strings.Join(got, "|") != "receive|very rare" {
		t.Errorf("%q", got)
	}
}

func TestInHostname(t *testing.T) {
	line := "The portal at sso.acme-web01.acme.local, see (https://x.example/a_b) and web01 alone."
	at := func(s string) int { return strings.Index(line, s) + 1 }
	for word, want := range map[string]bool{"web01.": true, "acme.local": true, "a_b": true, "web01 alone": false, "portal": false} {
		w := strings.Fields(word)[0]
		if got := InHostname(line, at(word), len(strings.TrimSuffix(w, "."))); got != want {
			t.Errorf("%q: %v", word, got)
		}
	}
}

func TestUnknownRules(t *testing.T) {
	got := unknownRules([]byte("Warning: Cannot disable unknown rule 'Bogus'.\nNote: x\nWarning: Cannot disable unknown rule 'Nope'.\n"))
	if strings.Join(got, ",") != "Bogus,Nope" {
		t.Errorf("%q", got)
	}
}

func TestTokenLike(t *testing.T) {
	for w, want := range map[string]bool{
		"q7Rz2Xv9Lm4Tk8Wb3Np6Hd1Yc5Fj0Gs":  true,
		"YWRtaW46UzNjcjN0UGFzcw==":         true,
		"8846f7eaee8fb117ad06bdd830b7586c": true,
		"recieved":                         false,
		"web01":                            false,
		"internationalisation":             false,
		"CVE-2024-3094":                    false,
	} {
		if TokenLike(w) != want {
			t.Errorf("TokenLike(%q) = %v", w, !want)
		}
	}
	if got := MaskTokens("Did you mean to spell `q7Rz2Xv9Lm4Tk8Wb3Np6Hd1Yc5Fj0Gs` this way? `recieved`"); got != "Did you mean to spell `q7Rz…(31 chars)` this way? `recieved`" {
		t.Errorf("MaskTokens: %q", got)
	}
}
