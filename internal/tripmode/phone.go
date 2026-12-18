package tripmode

import (
	"fmt"
	"strings"
)

// NormalizePhone turns common Nigerian formats into E.164 (+234...).
// Numbers already in international form are kept.
func NormalizePhone(raw string) (string, error) {
	var b strings.Builder
	for i, r := range strings.TrimSpace(raw) {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '+' && i == 0:
			b.WriteRune(r)
		case r == ' ' || r == '-' || r == '(' || r == ')' || r == '.':
		default:
			return "", fmt.Errorf("phone number has an unexpected character")
		}
	}
	p := b.String()
	switch {
	case strings.HasPrefix(p, "+"):
	case strings.HasPrefix(p, "234") && len(p) == 13:
		p = "+" + p
	case strings.HasPrefix(p, "0") && len(p) == 11:
		p = "+234" + p[1:]
	case len(p) == 10 && (p[0] == '7' || p[0] == '8' || p[0] == '9'):
		p = "+234" + p
	default:
		return "", fmt.Errorf("phone number should look like 0803 123 4567 or +234 803 123 4567")
	}
	if len(p) < 8 || len(p) > 16 {
		return "", fmt.Errorf("phone number is the wrong length")
	}
	return p, nil
}
