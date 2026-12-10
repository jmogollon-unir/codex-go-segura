package safelog

import (
	"strings"
	"unicode"
)

func Clean(value string, limit int) string {
	var b strings.Builder
	for _, r := range value {
		if unicode.IsControl(r) {
			if r == '\n' || r == '\r' || r == '\t' {
				b.WriteByte(' ')
			}
			continue
		}
		b.WriteRune(r)
		if limit > 0 && b.Len() >= limit {
			break
		}
	}
	return strings.TrimSpace(b.String())
}
func MaskEmail(value string) string {
	clean := Clean(value, 320)
	parts := strings.Split(clean, "@")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "***"
	}
	local := []rune(parts[0])
	domain := strings.Split(parts[1], ".")
	if len(local) > 0 {
		local = local[:1]
	}
	maskedDomain := make([]string, len(domain))
	for i, label := range domain {
		if label == "" {
			maskedDomain[i] = "***"
			continue
		}
		r := []rune(label)
		maskedDomain[i] = string(r[:1]) + "***"
	}
	return string(local) + "***@" + strings.Join(maskedDomain, ".")
}
