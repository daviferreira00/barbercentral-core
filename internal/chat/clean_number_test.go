package chat

import "testing"

func TestCleanNumber(t *testing.T) {
	cases := map[string]string{
		"(11) 99999-8888":                "5511999998888",
		"11999998888":                    "5511999998888",
		"+55 11 99999-8888":              "5511999998888",
		"1133334444":                     "551133334444",
		"11 99999-8888 / 11 98888-7777":  "5511999998888",
		"11999998888; 11988887777":       "5511999998888",
		"11 99999-8888 ou 11 98888-7777": "5511999998888",
	}
	for in, want := range cases {
		if got := cleanNumber(in); got != want {
			t.Errorf("cleanNumber(%q) = %q, want %q", in, got, want)
		}
	}
}
