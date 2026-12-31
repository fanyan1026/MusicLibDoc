package naming

import "testing"

func TestParseTrackNoForms(t *testing.T) {
	cases := []struct {
		in   string
		want int
		ok   bool
	}{
		{"7", 7, true},
		{" 07 ", 7, true},
		{"7/12", 7, true},
		{"7／12", 7, true},
		{"1-05", 5, true},
		{" 2 - 11 ", 11, true},
		{"012", 12, true},
		{"", 0, false},
		{"   ", 0, false},
		{"A1", 1, true},
		{"无曲号", 0, false},
		{"-1", 1, true},
	}
	for _, c := range cases {
		got, ok := ParseTrackNo(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("ParseTrackNo(%q)=(%d,%v)，应为 (%d,%v)", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestDiscNoForms(t *testing.T) {
	cases := map[string]int{
		"":        0,
		"2":       2,
		"2/3":     2,
		"Disc 2":  2,
		"CD1":     1,
		" 3 - 1 ": 3,
		"未知":      0,
	}
	for in, want := range cases {
		if got := DiscNo(in); got != want {
			t.Errorf("DiscNo(%q)=%d，应为 %d", in, got, want)
		}
	}
}

func TestNormTrackNoKeepsThreeDigitsAndDiscTrackForms(t *testing.T) {
	cases := map[string]string{
		"":       "",
		"0":      "",
		"7":      "007",
		" 07 ":   "007",
		"7/12":   "007",
		"1-05":   "005",
		"1000":   "1000",
		"Disc 3": "003",
		"无":      "",
	}
	for in, want := range cases {
		if got := NormTrackNo(in); got != want {
			t.Errorf("NormTrackNo(%q)=%q，应为 %q", in, got, want)
		}
	}
}
