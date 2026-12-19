package tracker

import (
	"strings"
	"unicode"
)

// MaxTextRunes caps the length of any display string taken from an upstream site.
const MaxTextRunes = 200

// SanitizeText cleans a string taken from an untrusted upstream site before it
// is stored, displayed, emailed, or logged. It drops invalid UTF-8, control
// characters (including terminal escape sequences' ESC byte), and Unicode
// format characters (bidirectional overrides, zero-width characters) that can
// make text display differently than it reads. Whitespace runs collapse to a
// single space and the result is truncated to max runes.
func SanitizeText(s string, max int) string {
	var b strings.Builder
	for _, r := range strings.ToValidUTF8(s, "") {
		switch {
		case unicode.IsSpace(r):
			b.WriteRune(' ')
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			continue
		default:
			b.WriteRune(r)
		}
	}
	out := []rune(strings.Join(strings.Fields(b.String()), " "))
	if len(out) > max {
		out = out[:max]
	}
	return strings.TrimSpace(string(out))
}
