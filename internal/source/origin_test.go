package source

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/deepnoodle-ai/decide/internal/template"
)

// Every item and part read from a file says where its content starts, so
// a position in the content can be given in the file: the file between the
// offsets of the content's start and end is the content, with its CRLF line
// breaks, and the line is the one it starts on.
func TestOriginsPointIntoTheFile(t *testing.T) {
	defer func(n int) { MaxItemBytes = n }(MaxItemBytes)
	long := strings.Repeat("é", 40)
	file := "# Title\r\n\r\nfirst paragraph\r\nstill first\r\n\r\n## Next\r\n\r\n" + long + "\r\n\r\nlast line\r\n"
	goText := "package a\n\nfunc A() {}\n\nfunc B() {\n\treturn\n}\n"
	mixed := "one\r\ntwo\nthree\r\nfour\n"
	tree(t, map[string]string{"doc.md": file, "a.go": goText, "mixed.txt": mixed})
	check := func(name string, state json.RawMessage, o *Origin, text string) {
		t.Helper()
		var s struct {
			Content string `json:"content"`
		}
		if err := json.Unmarshal(state, &s); err != nil || o == nil {
			t.Fatalf("%s: origin %v, state %s", name, o, state)
		}
		end := o.FileOffset(s.Content, len(s.Content))
		if got := strings.ReplaceAll(text[o.Offset:end], "\r\n", "\n"); got != s.Content {
			t.Errorf("%s: the file at %d:%d is %q, want %q", name, o.Offset, end, got, s.Content)
		}
		if line := strings.Count(text[:o.Offset], "\n") + 1; line != o.Line {
			t.Errorf("%s: line %d, want %d", name, o.Line, line)
		}
	}
	for _, each := range []string{template.EachFile, template.EachParagraph, template.EachSection} {
		items, _ := walk(t, []string{"doc.md"}, "", Options{Each: each})
		for _, it := range items {
			check(each+" "+it.Label, it.State, it.Origin, file)
		}
	}
	items, _ := walk(t, []string{"a.go"}, "", Options{Each: template.EachFunction})
	for _, it := range items {
		check(it.Label, it.State, it.Origin, goText)
	}
	// A file with both kinds of line break.
	items, _ = walk(t, []string{"mixed.txt"}, "", Options{Each: template.EachFile})
	if len(items) != 1 || items[0].Origin.CRLF || len(items[0].Origin.CR) != 2 {
		t.Fatalf("mixed origin = %+v", items[0].Origin)
	}
	check("mixed", items[0].State, items[0].Origin, mixed)

	// Parts, including pieces of one long line.
	MaxItemBytes = StateRoom + len("doc.md") + 30
	items, _ = walk(t, []string{"doc.md"}, "", Options{Each: template.EachFile})
	if len(items) != 1 || len(items[0].Parts) < 4 {
		t.Fatalf("items = %+v", items)
	}
	for _, p := range items[0].Parts {
		check("part "+p.Lines, p.State, p.Origin, file)
	}
}
