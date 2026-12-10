// Package prosecheck holds what every prosecheck package shares from the repo
// root: the pins in the versions file. The checks themselves are in lint,
// spell, style and secrets; the command is cmd/prosecheck.
package prosecheck

import (
	_ "embed"
	"fmt"
	"runtime"

	"go.yaml.in/yaml/v3"
)

//go:embed versions
var versionsFile []byte

// Versions is the versions file: every pinned version in the repo.
type Versions struct {
	// Prosecheck is this tool's release.
	Prosecheck string `yaml:"prosecheck"`
	// Backends are the wrapped tools, by executable name.
	Backends map[string]Backend `yaml:"backends"`
}

// Backend is one wrapped tool's pin.
type Backend struct {
	Version string `yaml:"version"`
	// Assets are the downloads, keyed "<os>/<arch>" (linux/amd64).
	Assets map[string]Asset `yaml:"assets"`
}

// Asset is one download of a backend.
type Asset struct {
	URL    string `yaml:"url"`
	SHA256 string `yaml:"sha256"`
	// Path is the executable inside the archive; empty when the download is
	// the executable itself.
	Path string `yaml:"path"`
}

// Pins parses the embedded versions file. It panics on a broken file, which
// the repo's own tests catch before any release.
func Pins() Versions {
	v, err := ParseVersions(versionsFile)
	if err != nil {
		panic(err)
	}
	return v
}

// Version is this tool's release, as the versions file pins it.
func Version() string { return Pins().Prosecheck }

// ParseVersions parses a versions file.
func ParseVersions(b []byte) (Versions, error) {
	var v Versions
	if err := yaml.Unmarshal(b, &v); err != nil {
		return v, fmt.Errorf("versions: %w", err)
	}
	if v.Prosecheck == "" {
		return v, fmt.Errorf("versions: prosecheck is required")
	}
	for name, b := range v.Backends {
		if b.Version == "" {
			return v, fmt.Errorf("versions: backend %s has no version", name)
		}
	}
	return v, nil
}

// Asset gives the backend's download for this OS and arch.
func (b Backend) Asset() (Asset, bool) {
	a, ok := b.Assets[runtime.GOOS+"/"+runtime.GOARCH]
	return a, ok
}
