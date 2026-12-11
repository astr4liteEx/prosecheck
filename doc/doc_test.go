package doc

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/astr4liteEx/report/sdk"
)

func TestIndex(t *testing.T) {
	md, txt := &Doc{Markdown: true}, &Doc{}
	if StageName(0, md) != "in/0.md" || StageName(3, txt) != "in/3.txt" {
		t.Errorf("stage names")
	}
	for path, want := range map[string]int{"in/1.md": 1, "/tmp/x/work/in/0.txt": 0, "in/5.md": -1, "other/1.md": -1, "in/extra-1.md": -1} {
		if got := Index(path, 2); got != want {
			t.Errorf("Index(%q) = %d, want %d", path, got, want)
		}
	}
}

func TestLineAndSpan(t *testing.T) {
	d := &Doc{Text: []byte("ab\r\ncdé fg\n")}
	if d.Line(1) != "ab" || d.Line(2) != "cdé fg" || d.Line(9) != "" {
		t.Errorf("lines")
	}
	if d.Span(2, 1, 4) != "cdé" || d.Span(2, 5, 99) != "cdé fg" {
		t.Errorf("span")
	}
	if ByteColumn("héllo", 3) != 4 {
		t.Errorf("ByteColumn")
	}
}

func TestFromItem(t *testing.T) {
	file := filepath.Join(t.TempDir(), "F-001.md")
	os.WriteFile(file, []byte("---\nid: F-001\ntitle: Weak pasword\n---\n\n## Proof\n\n![the screan](evidence/a.png)\n"), 0o644)
	d, err := FromItem("findings/F-001.md", "F-001", "r1", "Weak pasword", &sdk.Lines{File: file, Keys: map[string]sdk.Position{"title": {Line: 3, Column: 1}}})
	if err != nil || !d.Markdown || d.File != file || d.Rev != "r1" {
		t.Fatalf("%+v %v", d, err)
	}
	if len(d.Pieces) != 1 || d.Pieces[0] != (Piece{Text: "Weak pasword", Line: 3, Col: 8}) {
		t.Errorf("title piece: %+v", d.Pieces)
	}
	d.AddCaptions([]sdk.Evidence{
		{Finding: "F-001", Asset: sdk.Asset{Source: sdk.SourceBody, Image: true, Text: "the screan"}, Line: 8},
		{Finding: "F-002", Asset: sdk.Asset{Source: sdk.SourceBody, Image: true, Text: "other"}, Line: 8},
	})
	if len(d.Pieces) != 2 || d.Pieces[1] != (Piece{Text: "the screan", Line: 8, Col: 3}) {
		t.Errorf("caption piece: %+v", d.Pieces)
	}
	if _, err := FromItem("x", "F-1", "", "", &sdk.Lines{}); err != ErrNoFile {
		t.Errorf("no file: %v", err)
	}
	if _, err := FromItemRead("x", "F-1", "", "", &sdk.Lines{File: file}, func(string) ([]byte, error) {
		return nil, os.ErrPermission
	}); !errors.Is(err, os.ErrPermission) {
		t.Errorf("read error: %v", err)
	}
}
