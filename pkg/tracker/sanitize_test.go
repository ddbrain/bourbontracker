package tracker

import (
	"strings"
	"testing"
)

func TestSanitizeText(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"plain", "Blanton's Gold", "Blanton's Gold"},
		{"whitespace collapses", "  Weller\n\t12\r\nYear  ", "Weller 12 Year"},
		{"terminal escape", "Stagg\x1b[2J\x1b]0;pwned\x07 Jr", "Stagg[2J]0;pwned Jr"},
		{"github workflow command", "x\n::add-mask::secret", "x ::add-mask::secret"},
		{"bidi override", "Pappy\u202Eetanimret\u202C", "Pappyetanimret"},
		{"zero width", "E\u200bH\u200d Taylor\ufeff", "EH Taylor"},
		{"invalid utf8", "Eagle\xffRare", "EagleRare"},
		{"nul byte", "Rock\x00Hill", "RockHill"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := SanitizeText(tc.in, MaxTextRunes); got != tc.want {
				t.Fatalf("SanitizeText(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
	if got := SanitizeText(strings.Repeat("é", 500), MaxTextRunes); len([]rune(got)) != MaxTextRunes {
		t.Fatalf("not truncated to %d runes: %d", MaxTextRunes, len([]rune(got)))
	}
}

func TestNormalizeProductNameSanitizes(t *testing.T) {
	if got := NormalizeProductName("Blantons\x1b[31m\u202E Gold"); got != "Blanton's[31m Gold" {
		t.Fatalf("got %q", got)
	}
}
