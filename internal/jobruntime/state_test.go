package jobruntime

import "testing"

func TestStateTerminal(t *testing.T) {
	for _, s := range []State{StateQueued, StateRunning, StateCancelling, ""} {
		if s.Terminal() {
			t.Fatalf("%q 不应为终态", s)
		}
	}
	for _, s := range []State{StateDone, StateError, StateCancelled} {
		if !s.Terminal() {
			t.Fatalf("%q 应为终态", s)
		}
	}
}

func TestCanTransition(t *testing.T) {
	cases := []struct {
		from, to State
		want     bool
	}{
		{"", StateRunning, true},
		{StateQueued, StateRunning, true},
		{StateQueued, StateCancelled, true},
		{StateRunning, StateCancelling, true},
		{StateRunning, StateDone, true},
		{StateCancelling, StateError, true},
		{StateCancelling, StateRunning, false},
		{StateDone, StateError, false},
		{StateError, StateDone, false},
		{StateCancelled, StateRunning, false},
		{State("legacy-unknown"), StateDone, true},
	}
	for _, c := range cases {
		if got := CanTransition(c.from, c.to); got != c.want {
			t.Fatalf("CanTransition(%q,%q)=%v want %v", c.from, c.to, got, c.want)
		}
	}
}
