package jobruntime

import "testing"

func TestTaskFuncRunsAndNilIsSafe(t *testing.T) {
	type state struct{ n int }
	var task Task[*state] = TaskFunc[*state](func(s *state) { s.n++ })
	st := &state{}
	task.Run(st)
	if st.n != 1 {
		t.Fatalf("task n = %d, want 1", st.n)
	}
	var nilTask TaskFunc[*state]
	nilTask.Run(st)
	if st.n != 1 {
		t.Fatalf("nil task changed state: %d", st.n)
	}
}
