package safelog

import (
	"strings"
	"testing"
)

func TestCleanRemovesControlCharactersAndMaskEmailHidesLocalAndDomain(t *testing.T) {
	clean := Clean("name\r\n@example.com\x00\t", 100)
	if strings.ContainsAny(clean, "\r\n\x00\t") {
		t.Fatalf("control chars remained: %q", clean)
	}
	masked := MaskEmail("person@example.com")
	if masked == "person@example.com" || strings.Contains(masked, "person") || strings.Contains(masked, "example") {
		t.Fatalf("email not sufficiently masked: %q", masked)
	}
}
