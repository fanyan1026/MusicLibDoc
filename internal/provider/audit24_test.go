package provider

import "testing"

func TestLuceneEscape(t *testing.T) {
	cases := map[string]string{
		"AC/DC":             `AC\/DC`,
		"Simon & Garfunkel": `Simon \& Garfunkel`,
		`A "B" (C)`:         `A \"B\" \(C\)`,
		"周杰伦":               "周杰伦",
	}
	for in, want := range cases {
		if got := luceneEscape(in); got != want {
			t.Fatalf("luceneEscape(%q) = %q，应为 %q", in, got, want)
		}
	}
}
