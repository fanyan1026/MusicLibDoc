package playback

import "testing"

func BenchmarkProbeGateRun(b *testing.B) {
	g := newProbeGate(4)
	fn := func() (ProbeInfo, bool) {
		return ProbeInfo{Codec: "flac"}, true
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		info, ok, _ := g.run(fn)
		if !ok || info.Codec != "flac" {
			b.Fatalf("unexpected result: %+v ok=%v", info, ok)
		}
	}
}
