package prosecheck

import (
	"regexp"
	"testing"
)

func TestVersionsParse(t *testing.T) {
	v := Pins()
	if !regexp.MustCompile(`^v\d+\.\d+\.\d+$`).MatchString(v.Prosecheck) {
		t.Errorf("versions: %+v", v)
	}
	for name, b := range v.Backends {
		for _, p := range []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64"} {
			if _, ok := b.Assets[p]; !ok {
				t.Errorf("%s has no %s build", name, p)
			}
		}
		for key, a := range b.Assets {
			if !regexp.MustCompile(`^(linux|darwin)/(amd64|arm64)$`).MatchString(key) {
				t.Errorf("%s: asset key %q isn't <linux|darwin>/<amd64|arm64>", name, key)
			}
			if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(a.SHA256) || a.URL == "" {
				t.Errorf("%s %s: needs a url and a sha256", name, key)
			}
		}
	}
}

func TestParseVersionsErrors(t *testing.T) {
	for _, bad := range []string{"backends: {}\n", "prosecheck: v0.1.0\nbackends: {x: {}}\n", "::"} {
		if _, err := ParseVersions([]byte(bad)); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}
