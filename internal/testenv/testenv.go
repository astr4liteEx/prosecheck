// Package testenv gives tests the pinned backends.
package testenv

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/astr4liteEx/prosecheck/backend"
)

// RepoRoot is the prosecheck checkout.
func RepoRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..")
}

// Backend finds the pinned backend name as prosecheck would, and skips the
// test when there is none (fails it under CI=true). Call it before
// changing XDG_DATA_HOME, which is where the private backends folder is.
func Backend(t testing.TB, name string) *backend.Backend {
	t.Helper()
	b, err := backend.Find(name)
	if err == nil {
		return b
	}
	if os.Getenv("CI") == "true" {
		t.Fatalf("%v", err)
	}
	t.Skipf("%v", err)
	return nil
}
