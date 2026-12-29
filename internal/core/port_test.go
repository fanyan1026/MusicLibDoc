package core

import "testing"

func TestValidPort(t *testing.T) {
	cases := []struct {
		port int
		want bool
	}{
		{-1, false}, {0, false}, {1, true}, {80, true}, {65535, true}, {65536, false},
	}
	for _, tc := range cases {
		if got := ValidPort(tc.port); got != tc.want {
			t.Fatalf("ValidPort(%d) = %v, want %v", tc.port, got, tc.want)
		}
	}
}
