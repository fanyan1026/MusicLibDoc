package core

import "testing"

func TestNormKeyASCIIFastPath(t *testing.T) {
	cases := map[string]string{
		"  Hello, World! ": "helloworld",
		"A(B)c":            "ac",
		"A(B)c[D]e":        "ace",
		"a(b":              "ab",
		"a(b\nc)":          "abc",
		"25 (Deluxe)":      "25",
	}
	for in, want := range cases {
		if got := NormKey(in); got != want {
			t.Errorf("NormKey(%q)=%q，应为 %q", in, got, want)
		}
	}
}