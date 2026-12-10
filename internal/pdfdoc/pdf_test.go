package pdfdoc

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestGenerateEmitsValidPDFStructureAndEscapesText(t *testing.T) {
	lines := []string{"Título (especial) \\ cierre"}
	for i := 0; i < 100; i++ {
		lines = append(lines, fmt.Sprintf("line %d", i))
	}
	data, e := Generate(lines)
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.HasPrefix(data, []byte("%PDF-1.4")) || !bytes.Contains(data, []byte("/Type /Page ")) || !bytes.Contains(data, []byte("xref\n")) {
		t.Fatalf("invalid PDF structure: %.80s", data)
	}
	if !bytes.Contains(data, []byte(`T\355tulo \(especial\) \\ cierre`)) {
		t.Fatalf("PDF text literals not escaped/encoded: %q", data)
	}
	if !bytes.Contains(data, []byte("/Count 3")) {
		t.Fatalf("expected three pages: %q", data)
	}
	if !strings.HasSuffix(string(data), "%%EOF\n") {
		t.Fatal("missing PDF end marker")
	}
}
