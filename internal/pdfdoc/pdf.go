// Package pdfdoc provides a small dependency-free PDF writer for plain text reports.
package pdfdoc

import (
	"bytes"
	"fmt"
	"strings"
	"unicode"
)

const linesPerPage = 48

func Generate(lines []string) ([]byte, error) {
	if len(lines) > 10000 {
		return nil, fmt.Errorf("PDF line limit exceeded")
	}
	expanded := make([]string, 0, len(lines))
	for _, line := range lines {
		expanded = append(expanded, wrap(line, 105)...)
	}
	if len(expanded) == 0 {
		expanded = []string{"TicketFlow report"}
	}
	pageCount := (len(expanded) + linesPerPage - 1) / linesPerPage
	objects := make([][]byte, 3+2*pageCount)
	objects[0] = []byte(`<< /Type /Catalog /Pages 2 0 R >>`)
	kids := make([]string, 0, pageCount)
	fontID := 3 + 2*pageCount
	for i := 0; i < pageCount; i++ {
		pageID := 3 + i
		streamID := 3 + pageCount + i
		kids = append(kids, fmt.Sprintf("%d 0 R", pageID))
		start := i * linesPerPage
		end := start + linesPerPage
		if end > len(expanded) {
			end = len(expanded)
		}
		var content strings.Builder
		content.WriteString("BT\n/F1 9 Tf\n45 800 Td\n13 TL\n")
		for _, line := range expanded[start:end] {
			content.WriteByte('(')
			content.WriteString(literal(line))
			content.WriteString(") Tj\nT*\n")
		}
		content.WriteString("ET\n")
		stream := content.String()
		objects[pageID-1] = []byte(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Resources << /Font << /F1 %d 0 R >> >> /Contents %d 0 R >>", fontID, streamID))
		objects[streamID-1] = []byte(fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(stream), stream))
	}
	objects[1] = []byte(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), pageCount))
	objects[fontID-1] = []byte("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	offsets := make([]int, len(objects)+1)
	for i, obj := range objects {
		offsets[i+1] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n", i+1)
		out.Write(obj)
		out.WriteString("\nendobj\n")
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets[1:] {
		fmt.Fprintf(&out, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return out.Bytes(), nil
}

func wrap(s string, max int) []string {
	r := []rune(s)
	if len(r) == 0 {
		return []string{""}
	}
	out := []string{}
	for len(r) > max {
		cut := max
		for cut > max*3/4 && !unicode.IsSpace(r[cut]) {
			cut--
		}
		if cut == 0 {
			cut = max
		}
		out = append(out, strings.TrimSpace(string(r[:cut])))
		r = []rune(strings.TrimSpace(string(r[cut:])))
	}
	out = append(out, string(r))
	return out
}
func literal(s string) string {
	var b strings.Builder
	for _, r := range s {
		v, ok := winAnsi(r)
		if !ok {
			v = '?'
		}
		switch v {
		case '(', ')', '\\':
			b.WriteByte('\\')
			b.WriteByte(byte(v))
		default:
			if v < 32 || v >= 127 {
				fmt.Fprintf(&b, "\\%03o", v)
			} else {
				b.WriteByte(byte(v))
			}
		}
	}
	return b.String()
}
func winAnsi(r rune) (byte, bool) {
	if r >= 0x20 && r <= 0x7e || r >= 0xa0 && r <= 0xff {
		return byte(r), true
	}
	mapping := map[rune]byte{'€': 0x80, '‚': 0x82, 'ƒ': 0x83, '„': 0x84, '…': 0x85, '†': 0x86, '‡': 0x87, 'ˆ': 0x88, '‰': 0x89, 'Š': 0x8a, '‹': 0x8b, 'Œ': 0x8c, 'Ž': 0x8e, '‘': 0x91, '’': 0x92, '“': 0x93, '”': 0x94, '•': 0x95, '–': 0x96, '—': 0x97, '˜': 0x98, '™': 0x99, 'š': 0x9a, '›': 0x9b, 'œ': 0x9c, 'ž': 0x9e, 'Ÿ': 0x9f}
	v, ok := mapping[r]
	return v, ok
}
