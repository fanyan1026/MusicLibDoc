package jobs

// 无损检测任务的选片与结果整形：这两步决定「跑多少首」和「写什么字段」，
// 一旦选错就会把整库重复检测或把结论写歪，不需要真解码音频即可覆盖。

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/lossless"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func writeFake(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("not really audio"), 0o644); err != nil {
		t.Fatalf("写测试文件失败：%v", err)
	}
	return p
}

func TestCollectLosslessFiltersAndIncremental(t *testing.T) {
	tempLibrary(t)
	dir := t.TempDir()
	flac1 := writeFake(t, dir, "a.flac")
	flac2 := writeFake(t, dir, "b.flac")
	mp3 := writeFake(t, dir, "c.mp3")

	// b.flac 带一条与文件签名一致的旧结论：增量模式应跳过它。
	recB := map[string]any{"id": "b", "path": flac2, "lossless": map[string]any{"sig": audioSig(flac2)}}
	if err := saveTestTrackObjs([]map[string]any{
		{"id": "a", "path": flac1},
		recB,
		{"id": "c", "path": mp3},
		{"id": "d", "path": filepath.Join(dir, "missing.flac")},
	}, nil); err != nil {
		t.Fatalf("写库失败：%v", err)
	}

	j := Default.NewJob("t", "lossless")
	got := collectLosslessItems(j, false, 0)
	if len(got) != 1 || got[0].id != "a" {
		t.Fatalf("增量模式应只选中 a.flac，实际 %+v", got)
	}
	// mp3 天生有损不进队列；missing.flac stat 不到也不进队列。
	for _, it := range got {
		if it.id == "c" || it.id == "d" {
			t.Fatalf("不该选中 %s", it.id)
		}
	}

	force := collectLosslessItems(j, true, 0)
	if len(force) != 2 {
		t.Fatalf("force 模式应选中两首无损，实际 %d", len(force))
	}

	limited := collectLosslessItems(j, true, 1)
	if len(limited) != 1 {
		t.Fatalf("limit=1 应只选一首，实际 %d", len(limited))
	}
}

func TestCollectLosslessStopsOnCancel(t *testing.T) {
	tempLibrary(t)
	dir := t.TempDir()
	if err := saveTestTrackObjs([]map[string]any{{"id": "a", "path": writeFake(t, dir, "a.flac")}}, nil); err != nil {
		t.Fatalf("写库失败：%v", err)
	}
	j := Default.NewJob("t", "lossless")
	j.RequestCancel()
	if got := collectLosslessItems(j, true, 0); got != nil {
		t.Fatalf("已取消时应返回 nil 表示不继续，实际 %+v", got)
	}
}

func TestCollectLosslessScopedToSelectedAlbums(t *testing.T) {
	tempLibrary(t)
	dir := t.TempDir()
	flacA := writeFake(t, dir, "a.flac")
	flacB := writeFake(t, dir, "b.flac")
	flacNoAlbum := writeFake(t, dir, "c.flac")
	if err := saveTestTrackObjs([]map[string]any{
		{"id": "a", "path": flacA, "album_id": "al-a"},
		{"id": "b", "path": flacB, "album_id": "al-b"},
		{"id": "c", "path": flacNoAlbum},
	}, nil); err != nil {
		t.Fatalf("写库失败：%v", err)
	}

	scope := albumIDSet([]string{" al-a ", "", "al-a"})
	if len(scope) != 1 || !scope["al-a"] {
		t.Fatalf("albumIDSet 应去空白去重，实际 %v", scope)
	}
	if albumIDSet([]string{"", "  "}) != nil {
		t.Fatal("空专辑列表应按整库语义返回 nil")
	}

	j := Default.NewJob("t", "lossless")
	got := collectLosslessItemsScoped(j, true, 0, scope)
	if len(got) != 1 || got[0].id != "a" {
		t.Fatalf("只应选中所属专辑 al-a 的曲目，实际 %+v", got)
	}
	if full := collectLosslessItems(j, true, 0); len(full) != 3 {
		t.Fatalf("整库应选中 3 首，实际 %d", len(full))
	}
}

func TestApplyAlbumConsistencyScopedToSelectedAlbums(t *testing.T) {
	tempLibrary(t)
	dir := t.TempDir()
	recs := make([]map[string]any, 0, 8)
	for _, album := range []string{"al-a", "al-b"} {
		for i, level := range []string{lossless.LevelFake, lossless.LevelFake, lossless.LevelOK, lossless.LevelOK} {
			id := album + string(rune('0'+i))
			recs = append(recs, map[string]any{
				"id": id, "path": writeFake(t, dir, id+".flac"), "album_id": album,
				"lossless": map[string]any{"level": level},
			})
		}
	}
	if err := saveTestTrackObjs(recs, nil); err != nil {
		t.Fatalf("写库失败：%v", err)
	}
	j := Default.NewJob("t", "lossless")
	hinted, failed := applyAlbumConsistency(j, map[string]bool{"al-a": true})
	if failed || hinted != 2 {
		t.Fatalf("只给所选专辑 al-a 加线索应命中 2 首，实际 hinted=%d failed=%v", hinted, failed)
	}
	infoA, _ := losslessInfoFromObj(trackObjByID("al-a2")["lossless"])
	infoB, _ := losslessInfoFromObj(trackObjByID("al-b2")["lossless"])
	if !infoA.HasReason(lossless.ReasonAlbumMixedSource) {
		t.Fatalf("所选专辑 al-a 的 ok 曲目应加一致性线索：%+v", infoA)
	}
	if infoB.HasReason(lossless.ReasonAlbumMixedSource) {
		t.Fatalf("未选专辑 al-b 不应被改写：%+v", infoB)
	}
}

func TestApplyAlbumConsistencyReportsFailureWhenLeaseInvalid(t *testing.T) {
	resetScanSlotLeaseForTest()
	t.Cleanup(resetScanSlotLeaseForTest)
	tempLibrary(t)
	dir := t.TempDir()
	recs := make([]map[string]any, 0, 4)
	for i, level := range []string{lossless.LevelFake, lossless.LevelFake, lossless.LevelOK, lossless.LevelOK} {
		id := "al-a" + string(rune('0'+i))
		recs = append(recs, map[string]any{
			"id": id, "path": writeFake(t, dir, id+".flac"), "album_id": "al-a",
			"lossless": map[string]any{"level": level},
		})
	}
	if err := saveTestTrackObjs(recs, nil); err != nil {
		t.Fatalf("写库失败：%v", err)
	}
	j := Default.NewJob("t", "lossless")
	j.scanSlotHeld = true
	j.claimScanSlotLease()
	if j.scanSlotLeaseToken() == 0 {
		t.Fatal("测试准备：应成功领取扫描槽位")
	}
	scanSlot.Revoke()
	if j.scanSlotLeaseValid() {
		t.Fatal("测试准备：撤销后租约应失效")
	}

	hinted, failed := applyAlbumConsistency(j, map[string]bool{"al-a": true})
	if !failed || hinted != 0 {
		t.Fatalf("租约失效时不得把未落盘线索报为成功：hinted=%d failed=%v", hinted, failed)
	}
	info, _ := losslessInfoFromObj(trackObjByID("al-a2")["lossless"])
	if info.HasReason(lossless.ReasonAlbumMixedSource) {
		t.Fatalf("租约失效后不应落库线索：%+v", info)
	}
}

func TestVerdictObjShape(t *testing.T) {
	v := lossless.Verdict{
		Level: lossless.LevelFake, CutoffHz: 19811.37, NyquistHz: 22050,
		CliffDB: 41.9, HFAttenuationDB: 23.62, Reasons: []string{lossless.ReasonCliff},
	}
	obj := codec.LosslessToMap(verdictInfo(v, "123-456"))
	if core.Str(obj["level"]) != "fake" || core.NumOr(obj["cutoff_hz"], 0) != 19811.4 {
		t.Fatalf("字段整形不对：%v", obj)
	}
	// 未检出截止统一写 -1，前端据此不画虚线。
	if core.NumOr(obj["cutoff_hz"], 0) == 0 {
		t.Fatalf("cutoff 不应为 0：%v", obj["cutoff_hz"])
	}
	if core.Str(obj["sig"]) != "123-456" {
		t.Fatalf("sig 没写入：%v", obj["sig"])
	}
	if parsed, ok := codec.LosslessFromAny(obj); !ok || parsed.Level != "fake" || parsed.CutoffHz != 19811.4 || parsed.Sig != "123-456" || !parsed.HasReason(lossless.ReasonCliff) {
		t.Fatalf("存储结构往返丢失字段：%+v", parsed)
	}
	if rs, ok := obj["reasons"].([]string); !ok || len(rs) != 1 {
		t.Fatalf("reasons 应为切片：%v", obj["reasons"])
	}
	noCut := codec.LosslessToMap(verdictInfo(lossless.Verdict{Level: lossless.LevelOK, CutoffHz: -1}, "x"))
	if core.NumOr(noCut["cutoff_hz"], 0) != -1 {
		t.Fatalf("未检出时应写 -1：%v", noCut["cutoff_hz"])
	}
}

func TestStartLosslessRejectsWhenBusy(t *testing.T) {
	tempLibrary(t)
	lease, ok := losslessSlot.TryAcquire("test-busy")
	if !ok {
		t.Fatal("测试准备：lossless 槽位应可占用")
	}
	defer lease.Release()
	if j := Default.StartLossless(false, 0); j != nil {
		t.Fatal("已有检测在跑时不应再起任务")
	}
}

func TestLosslessDetailTexts(t *testing.T) {
	cases := []struct {
		v    lossless.Verdict
		want string
	}{
		{lossless.Verdict{Level: lossless.LevelFake, CutoffHz: 19811, CliffDB: 42}, "疑似有损转码（内容止于 19.8kHz，落差 42dB）"},
		{lossless.Verdict{Level: lossless.LevelFake}, "疑似有损转码（容器内编码为有损格式）"},
		{lossless.Verdict{Level: lossless.LevelUpsampled, NyquistHz: 24000, CutoffHz: 22050}, "升频嫌疑（容器 24.0kHz，内容止于 22.1kHz）"},
		{lossless.Verdict{Level: lossless.LevelSuspect, CutoffHz: 22600, CliffDB: 25}, "存疑（截止 22.6kHz，落差 25dB）"},
		{lossless.Verdict{Level: lossless.LevelUnknown}, "无法判定（时长过短或没有可用信号）"},
		{lossless.Verdict{Level: lossless.LevelOK}, "无损"},
	}
	for _, c := range cases {
		if got := losslessDetail(c.v); got != c.want {
			t.Fatalf("%s 的文案 = %q，期望 %q", c.v.Level, got, c.want)
		}
	}
	// 扫描后复原 issue 用同一套口径，只少了落差。
	if got := (&model.TrackLossless{CutoffHz: 19811}).IssueDetail(); got != "疑似有损转码（内容止于 19.8kHz）" {
		t.Fatalf("issue 文案 = %q", got)
	}
	if got := (&model.TrackLossless{}).IssueDetail(); got != "疑似有损转码（容器内编码为有损格式）" {
		t.Fatalf("无截止值的 issue 文案 = %q", got)
	}
}

func losslessInfoFromObj(raw any) (*model.TrackLossless, bool) {
	return codec.LosslessFromAny(raw)
}
