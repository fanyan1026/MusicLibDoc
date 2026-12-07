package jobs

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

// 复检后的 sig 必须与扫描阶段用同一个函数构造，否则元素个数不同会让
// SameSig 永远为 false：修过的曲目下次扫描失去 reused 快路径，
// auto_try_sig 也被误判为文件变更而重置重试次数。
func TestRecheckTrackSigMatchesScanSig(t *testing.T) {
	path := "/music/artist/album/song.flac"
	lrc := "/music/artist/album/song.lrc"
	for _, bi := range []string{"", "std", "standard"} {
		cfg := core.Obj{"bi": bi}
		rec := core.Obj{"path": path, "lrc_path": lrc}

		fresh := RecheckTrack(rec, lrc, cfg)
		got, ok := fresh["sig"].([]interface{})
		if !ok || len(got) != 4 {
			t.Fatalf("bi=%q 复检 sig 应为 4 元素，实际 %v (%T)", bi, fresh["sig"], fresh["sig"])
		}
		want := scan.TrackSig(path, scan.LrcSigArr(lrc), cfg)
		if !scan.SameSig(got, want) {
			t.Fatalf("bi=%q 复检 sig 与扫描 sig 不一致：got=%v want=%v", bi, got, want)
		}
	}
}

// 复检 sig 必须随 bi 模式变化而不同 —— 这是第 4 个元素存在的意义。
func TestRecheckTrackSigVariesByBi(t *testing.T) {
	path := "/music/a/b/c.flac"
	lrc := ""
	// "" 与 "std" 都归一到 std；"inter" 才是另一种模式（normalizeBiMode）。
	sigStd := RecheckTrack(core.Obj{"path": path, "lrc_path": lrc}, lrc, core.Obj{"bi": "std"})["sig"]
	sigInter := RecheckTrack(core.Obj{"path": path, "lrc_path": lrc}, lrc, core.Obj{"bi": "inter"})["sig"]
	if scan.SameSig(sigStd, sigInter) {
		t.Fatalf("不同 bi 模式不应得到相同签名：%v", sigStd)
	}
}
