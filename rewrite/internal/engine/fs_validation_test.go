package engine

import (
	"testing"
	"unicode/utf16"
)

func TestUTF16LengthMatchesEncoding(t *testing.T) {
	for _, value := range []string{"", "abc", "目录", "😀", "a😀b", string([]byte{0xff, 'x'})} {
		want := len(utf16.Encode([]rune(value)))
		if got := utf16Length(value); got != want {
			t.Errorf("utf16Length(%q) = %d, want %d", value, got, want)
		}
	}
}

func TestRelativeValidationPreservesWindowsRules(t *testing.T) {
	valid := []string{
		"a/b.txt",
		"目录/文件.txt",
		"a/COM0.txt",
		"a/LPT10.txt",
		"a/CONSOLE.txt",
	}
	for _, name := range valid {
		if _, err := Relative(name); err != nil {
			t.Errorf("Relative(%q) = %v, want valid", name, err)
		}
	}
	invalid := []string{
		"",
		"a//b",
		"a/../b",
		"a/.",
		"a/b.",
		"a/b ",
		"a/CON",
		"a/con.txt",
		"a/PRN",
		"a/AUX",
		"a/NUL",
		"a/COM1",
		"a/com9.txt",
		"a/LPT1",
		"a/COM¹",
		"a/file.txt ",
		"a/<>",
	}
	for _, name := range invalid {
		if _, err := Relative(name); err == nil {
			t.Errorf("Relative(%q) succeeded, want error", name)
		}
	}
}

func TestExcludedMatcherPreservesRuleSemantics(t *testing.T) {
	tests := []struct {
		name  string
		rules []string
		want  bool
	}{
		{"deep/a/b.txt", []string{"deep/*.txt"}, true},
		{"deep/a/b.txt", []string{"[!x]*.txt"}, true},
		{"deep/a/b.txt", []string{"*.log"}, false},
		{"a/node_modules/b", []string{"node_modules"}, true},
		{"a/node_modules/b", []string{"z*/node_modules/*"}, false},
		{"a/b", []string{"["}, false},
		{"a/b", nil, false},
	}
	for _, test := range tests {
		if got := Excluded(test.name, test.rules); got != test.want {
			t.Errorf("Excluded(%q, %v) = %v, want %v", test.name, test.rules, got, test.want)
		}
	}
}
