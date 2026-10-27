package app

import "testing"

func TestValidatePairingCode(t *testing.T) {
	cases := []struct {
		name    string
		next    string
		current string
		wantErr bool
	}{
		{"留空交给引擎生成", "", "old-code", false},
		{"保持不变即使很短", "1234", "1234", false},
		{"改成 16 位以上", "0123456789abcdef", "old", false},
		{"改成过短的码", "123456", "old-code", true},
		{"改成空串不算短码", "", "", false},
		{"15 位仍不够", "0123456789abcde", "x", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := validatePairingCode(c.next, c.current)
			if (err != nil) != c.wantErr {
				t.Fatalf("validatePairingCode(%q, %q) = %v, wantErr %v", c.next, c.current, err, c.wantErr)
			}
		})
	}
}
