package notify

import (
	"strings"
	"unicode"
)

// Rune limits applied to user text. The ellipsis counts inside the limit.
const (
	TitleLimit   = 100
	MessageLimit = 500
	AppNameLimit = 50
)

const ellipsis = '…' // U+2026

// Sanitize is the single plain-text contract applied to every user string
// before any backend sees it. In order it:
//
//  1. replaces each CR, LF and tab with one space;
//  2. removes every remaining Unicode Cc (control) rune;
//  3. removes bidi controls U+202A–U+202E and U+2066–U+2069;
//  4. truncates to limit runes on a rune boundary. When text is cut, the last
//     rune is "…", so the result never exceeds limit runes. Text of exactly
//     limit runes is kept whole.
//
// Invalid UTF-8 bytes become U+FFFD. A limit below 1 yields "".
func Sanitize(s string, limit int) string {
	if limit < 1 {
		return ""
	}
	clean := strings.Map(func(r rune) rune {
		switch {
		case r == '\r', r == '\n', r == '\t':
			return ' '
		case unicode.Is(unicode.Cc, r):
			return -1
		case r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
			return -1
		}
		return r
	}, s)

	runes := []rune(clean)
	if len(runes) <= limit {
		return clean
	}
	return string(runes[:limit-1]) + string(ellipsis)
}

// IsBlank reports whether s is empty or only white space. Callers use it on a
// sanitised title to report failed "empty title".
func IsBlank(s string) bool {
	return strings.TrimSpace(s) == ""
}
