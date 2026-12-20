package notify

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSanitizeRules(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"plain", "hello", "hello"},
		{"cr lf tab become one space each", "a\rb\nc\td", "a b c d"},
		{"crlf is two spaces", "a\r\nb", "a  b"},
		{"nul removed", "a\x00b", "ab"},
		{"c0 control removed", "a\x07\x1bb", "ab"},
		{"del removed", "a\x7fb", "ab"},
		{"c1 control removed", "a\u0085\u009fb", "ab"},
		{"bidi embeddings removed", "a‪‫‬‭‮b", "ab"},
		{"bidi isolates removed", "a⁦⁧⁨⁩b", "ab"},
		{"bidi range edges kept outside", "a⁥⁪b", "a⁥⁪b"},
		{"invalid utf8 becomes replacement", "a\xffb", "a�b"},
		{"empty", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Sanitize(tc.in, 100); got != tc.want {
				t.Errorf("Sanitize(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestSanitizeLimit(t *testing.T) {
	tests := []struct {
		name  string
		in    string
		limit int
		want  string
	}{
		{"under limit", "abc", 5, "abc"},
		{"exactly at limit kept", "abcde", 5, "abcde"},
		{"one over cut with ellipsis", "abcdef", 5, "abcd…"},
		{"limit one", "abc", 1, "…"},
		{"limit one single rune kept", "a", 1, "a"},
		{"zero limit", "abc", 0, ""},
		{"negative limit", "abc", -3, ""},
		{"cjk one rune each, at limit", "你好世界", 4, "你好世界"},
		{"cjk cut", "你好世界啊", 4, "你好世…"},
		{"emoji one rune each", "😀😀😀😀", 3, "😀😀…"},
		{"cut never splits multibyte rune", "ééééé", 3, "éé…"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Sanitize(tc.in, tc.limit)
			if got != tc.want {
				t.Errorf("Sanitize(%q, %d) = %q, want %q", tc.in, tc.limit, got, tc.want)
			}
			if !utf8.ValidString(got) {
				t.Errorf("result %q is not valid UTF-8", got)
			}
			if tc.limit >= 0 && utf8.RuneCountInString(got) > tc.limit {
				t.Errorf("result has %d runes, limit %d", utf8.RuneCountInString(got), tc.limit)
			}
		})
	}
}

func TestSanitizeLimitsAreRunes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		limit int
	}{
		{"title", TitleLimit},
		{"message", MessageLimit},
		{"app name", AppNameLimit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at := strings.Repeat("好", tc.limit)
			if got := Sanitize(at, tc.limit); got != at {
				t.Errorf("text of exactly %d runes was changed", tc.limit)
			}
			got := Sanitize(at+"好", tc.limit)
			want := strings.Repeat("好", tc.limit-1) + "…"
			if got != want {
				t.Errorf("over-limit text = %q, want %q", got, want)
			}
		})
	}
	if TitleLimit != 100 || MessageLimit != 500 || AppNameLimit != 50 {
		t.Errorf("limits = %d/%d/%d, want 100/500/50", TitleLimit, MessageLimit, AppNameLimit)
	}
}

func TestSanitizeStripsBeforeCounting(t *testing.T) {
	// Removed runes must not count toward the limit.
	in := "a\x00b‮c"
	if got := Sanitize(in, 3); got != "abc" {
		t.Errorf("Sanitize(%q, 3) = %q, want %q", in, got, "abc")
	}
}

func TestIsBlank(t *testing.T) {
	for in, want := range map[string]bool{
		"":                      true,
		" ":                     true,
		Sanitize("\t\r\n", 100): true,
		Sanitize("\x00‮", 100):  true,
		"a":                     false,
		" a ":                   false,
	} {
		if got := IsBlank(in); got != want {
			t.Errorf("IsBlank(%q) = %v, want %v", in, got, want)
		}
	}
}
