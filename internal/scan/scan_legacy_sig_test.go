package scan

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// 旧库里的歌词签名经过 JSON 存盘后 mtime 是 float64。纳秒值超过 2^53，
// 直接和精确 int64 比较会几乎永远不相等，导致每次增量都重读全部 .lrc。
// 这里模拟一次数据库往返：内容、大小、mtime 都没变时必须复用旧 MD5。
func TestLrcSigArrCachedAcceptsDBFloatMtime(t *testing.T) {
	dir := t.TempDir()
	lrc := filepath.Join(dir, "a.lrc")
	if err := os.WriteFile(lrc, []byte("[00:01.00]AAAA"), 0o600); err != nil {
		t.Fatal(err)
	}
	mt := time.Unix(1700000000, 123000000)
	if err := os.Chtimes(lrc, mt, mt); err != nil {
		t.Fatal(err)
	}
	first := LrcSigArr(lrc)
	raw, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	var fromDB []interface{}
	if err := json.Unmarshal(raw, &fromDB); err != nil {
		t.Fatal(err)
	}
	old := map[string]any{"lrc_path": lrc, "sig": []interface{}{[]interface{}{0, 0, ""}, fromDB}}

	// 同大小改写内容，再把 mtime 改回原值：只有复用旧 MD5 才能通过。
	if err := os.WriteFile(lrc, []byte("[00:01.00]BBBB"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(lrc, mt, mt); err != nil {
		t.Fatal(err)
	}
	got := LrcSigArrCached(lrc, model.TrackFromObj(old))
	if coreStr(got[2]) != coreStr(first[2]) {
		t.Fatalf("数据库 float64 mtime 应命中歌词 MD5 缓存：first=%v got=%v", first, got)
	}
	if got[1] != mt.UnixNano() {
		t.Fatalf("命中后应把 mtime 升级为纳秒：%v", got[1])
	}
}

// 2.3.21 之前的签名用秒级 mtime。升级后的第一次增量必须能复用它并升级签名，
// 不能把整库当成已变更、逐首重读标签。
func TestLegacySecondsSigReusesAndMarksDirty(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "a.flac")
	lrc := filepath.Join(dir, "a.lrc")
	if err := os.WriteFile(audio, []byte("audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lrc, []byte("[00:01.00]AAAA"), 0o600); err != nil {
		t.Fatal(err)
	}
	mt := time.Unix(1700000000, 123000000)
	if err := os.Chtimes(audio, mt, mt); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(lrc, mt, mt); err != nil {
		t.Fatal(err)
	}
	cfg := testScanConfig(map[string]any{"bi": "std"})
	lrcSig := LrcSigArr(lrc)
	curSig := TrackSig(audio, lrcSig, cfg)
	oldSig := []interface{}{
		[]interface{}{int64(5), mt.Unix()},
		[]interface{}{int64(14), mt.Unix(), lrcSig[2]},
		RulesVer, "std",
	}
	id := TrackID(audio)
	old := model.TrackFromObj(map[string]any{"id": id, "path": audio, "rules": RulesVer, "sig": oldSig, "title": "旧标题",
		"auto_sig": SigText(oldSig), "auto_try_sig": SigKey(oldSig)})
	dirty := map[string]bool{}
	c := &trackAnalyzer{cfg: cfg, markDirty: func(id string) { dirty[id] = true }}
	rec, ok := c.reuseOldTrack(scanJob{path: audio}, old, true, curSig)
	if !ok {
		t.Fatal("秒级旧签名应对应未变更文件，必须复用")
	}
	if !SameSig(rec.Extra["sig"], curSig) {
		t.Fatalf("复用后应把签名升级为纳秒格式：%v", rec.Extra["sig"])
	}
	if rec.Title != "旧标题" {
		t.Fatalf("复用应保留旧记录字段：%+v", rec)
	}
	wantKey := SigKey(curSig)
	if coreStr(rec.Extra["auto_sig"]) != wantKey || coreStr(rec.Extra["auto_try_sig"]) != wantKey {
		t.Fatalf("旧签名迁移必须同步改写 auto_sig/auto_try_sig：%v / %v，期望 %s", rec.Extra["auto_sig"], rec.Extra["auto_try_sig"], wantKey)
	}
	if !dirty[id] {
		t.Fatal("签名升级必须标脏，否则新签名不会落库，下次还要再迁移")
	}

	// 数据库里的签名经过 JSON 读回后数字是 float64，也必须能识别。
	rawOld, err := json.Marshal(oldSig)
	if err != nil {
		t.Fatal(err)
	}
	var oldFromDB []interface{}
	if err := json.Unmarshal(rawOld, &oldFromDB); err != nil {
		t.Fatal(err)
	}
	oldDB := model.TrackFromObj(map[string]any{"id": id, "path": audio, "rules": RulesVer, "sig": oldFromDB, "title": "旧标题"})
	if _, ok := c.reuseOldTrack(scanJob{path: audio}, oldDB, true, curSig); !ok {
		t.Fatal("数据库 float64 旧签名也应能迁移")
	}

	// 文件大小变了就不能再按秒级旧签名复用。
	changed := []interface{}{
		[]interface{}{int64(6), curSig[0].([]interface{})[1]},
		curSig[1], RulesVer, "std",
	}
	if _, ok := c.reuseOldTrack(scanJob{path: audio}, old, true, changed); ok {
		t.Fatal("大小变化的文件不能复用旧签名")
	}
}

func coreStr(v interface{}) string {
	s, _ := v.(string)
	return s
}

// SigKey 必须让内存 int64 签名与 SQLite 读回的 float64 签名得到同一键；
// 非数组签名保持旧字符串口径，避免破坏只有字符串签名的旧记录/测试。
func TestSigKeyStableAcrossNumberKinds(t *testing.T) {
	mem := []interface{}{
		[]interface{}{int64(14), int64(1798344434123456789)},
		[]interface{}{[]interface{}{int64(14), int64(1798344434123456791), "md5"}},
		RulesVer, "std",
	}
	raw, err := json.Marshal(mem)
	if err != nil {
		t.Fatal(err)
	}
	var db interface{}
	if err := json.Unmarshal(raw, &db); err != nil {
		t.Fatal(err)
	}
	if !SameSig(mem, db) {
		t.Fatal("测试前提：归一后签名应判为同一个")
	}
	memKey, dbKey := SigKey(mem), SigKey(db)
	if memKey == "" || memKey != dbKey {
		t.Fatalf("int64 与 float64 的稳定签名键必须一致：%q vs %q", memKey, dbKey)
	}
	if SigKey("s1") != "s1" || SigText("s1") != "s1" {
		t.Fatalf("字符串签名应保持原文：%q / %q", SigKey("s1"), SigText("s1"))
	}
	if got := SigText(mem); got != SigText(db) {
		t.Fatalf("旧格式文本也应跨数字类型一致：%q vs %q", got, SigText(db))
	}
}

func jsonRoundTripForSig(t *testing.T, v interface{}) interface{} {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSigMatchesStoredAcrossNumberRendering(t *testing.T) {
	mem := []interface{}{
		[]interface{}{int64(14), int64(1798344434123456789)},
		[]interface{}{int64(14), int64(1798344434123456791), "md5"},
		RulesVer, "std",
	}
	db := jsonRoundTripForSig(t, mem)
	storedMem := fmt.Sprint(mem)
	storedDB := fmt.Sprint(db)
	for _, cur := range []interface{}{mem, db} {
		for _, stored := range []string{SigKey(mem), SigText(mem), storedMem, storedDB} {
			if !SigMatchesStored(stored, cur) {
				t.Fatalf("旧基线 %q 应匹配当前签名 %T", stored, cur)
			}
		}
	}
	for _, bad := range []string{"", "other", "[[14 1.79e+18] [14 1.79e+18 md5] " + RulesVer + " std", "[[14 x] [14 y md5] " + RulesVer + " std]"} {
		if SigMatchesStored(bad, db) {
			t.Fatalf("不匹配或损坏的基线不应误判命中：%q", bad)
		}
	}
	if !SigMatchesStored("s1", "s1") || SigMatchesStored("s2", "s1") {
		t.Fatal("纯字符串签名仍应保持精确比较")
	}

	// 无歌词时歌词签名末位是空串，fmt.Sprint 会产出连续空格和尾部空格；
	// 旧内存 int64 文本与数据库 float64 签名之间也必须匹配。
	noLrc := []interface{}{
		[]interface{}{int64(14), int64(1798344434123456789)},
		[]interface{}{int64(0), int64(0), ""},
		RulesVer, "std",
	}
	noLrcDB := jsonRoundTripForSig(t, noLrc)
	for _, cur := range []interface{}{noLrc, noLrcDB} {
		for _, stored := range []string{fmt.Sprint(noLrc), fmt.Sprint(noLrcDB), SigKey(noLrc), SigText(noLrc)} {
			if !SigMatchesStored(stored, cur) {
				t.Fatalf("无歌词旧基线 %q 应匹配当前签名 %T", stored, cur)
			}
		}
	}
	if SigMatchesStored("[[14 1798344434123456789] [0 0] "+RulesVer+" std]", noLrcDB) {
		t.Fatal("缺少空字符串元素的旧文本不应误判命中")
	}
}

func TestMigrateAutoBaselinesEquivalentOnly(t *testing.T) {
	oldSig := []interface{}{
		[]interface{}{int64(5), int64(1700000000)},
		[]interface{}{int64(14), int64(1700000000), "md5"},
		RulesVer, "std",
	}
	newSig := []interface{}{
		[]interface{}{int64(5), int64(1700000000123000000)},
		[]interface{}{int64(14), int64(1700000000123000000), "md5"},
		RulesVer, "std",
	}
	oldDB := jsonRoundTripForSig(t, oldSig)
	newDB := jsonRoundTripForSig(t, newSig)
	newKey := SigKey(newSig)
	oldText := fmt.Sprint(oldSig)

	rec := model.TrackFromObj(map[string]any{"auto_sig": oldText, "auto_try_sig": SigKey(oldSig)})
	if !MigrateAutoBaselines(&rec, oldDB, newSig) {
		t.Fatal("旧秒级签名等价时基线应迁移")
	}
	if rec.Extra["auto_sig"] != newKey || rec.Extra["auto_try_sig"] != newKey {
		t.Fatalf("基线未改写为当前规范键：%v", rec.Extra)
	}

	// 已经升级到纳秒 sig 的库：旧基线还是秒级文本，也必须迁移。
	rec2 := model.TrackFromObj(map[string]any{"auto_sig": oldText, "auto_try_sig": SigText(oldSig)})
	if !MigrateAutoBaselines(&rec2, newDB, newSig) {
		t.Fatal("已升级库里的旧秒级基线文本也应迁移")
	}
	if rec2.Extra["auto_sig"] != newKey || rec2.Extra["auto_try_sig"] != newKey {
		t.Fatalf("已升级库基线未改写：%v", rec2.Extra)
	}

	// 文件真的变了：不能把旧版本基线改写成新签名，否则变更会被跳过。
	changed := []interface{}{
		[]interface{}{int64(6), int64(1700000000123000000)},
		[]interface{}{int64(14), int64(1700000000123000000), "md5"},
		RulesVer, "std",
	}
	rec3 := model.TrackFromObj(map[string]any{"auto_sig": oldText})
	if MigrateAutoBaselines(&rec3, oldDB, changed) {
		t.Fatal("文件大小变化时不能迁移旧基线")
	}
	if rec3.Extra["auto_sig"] != oldText {
		t.Fatalf("文件变化时应保留旧基线：%v", rec3.Extra["auto_sig"])
	}

	// 已经是当前新签名的旧文本渲染（只是数字格式不同）应规范化为 JSON 键。
	rec4 := model.TrackFromObj(map[string]any{"auto_sig": fmt.Sprint(changed)})
	if !MigrateAutoBaselines(&rec4, oldDB, changed) || rec4.Extra["auto_sig"] != SigKey(changed) {
		t.Fatalf("当前签名的旧文本渲染应规范化：%v", rec4.Extra)
	}
}

func TestReuseOldTrackMigratesTextBaselineUnderSameSig(t *testing.T) {
	mem := []interface{}{
		[]interface{}{int64(14), int64(1798344434123456789)},
		[]interface{}{int64(14), int64(1798344434123456791), "md5"},
		RulesVer, "std",
	}
	db := jsonRoundTripForSig(t, mem)
	path := filepath.Join("/music", "a.flac")
	old := model.TrackFromObj(map[string]any{"id": TrackID(path), "path": path, "rules": RulesVer, "sig": db,
		"auto_sig": fmt.Sprint(mem), "auto_try_sig": SigText(mem), "title": "旧标题"})
	dirty := map[string]bool{}
	c := &trackAnalyzer{cfg: Config{BiMode: "std"}, markDirty: func(id string) { dirty[id] = true }}
	rec, ok := c.reuseOldTrack(scanJob{path: path}, old, true, mem)
	if !ok {
		t.Fatal("同名新签名应复用旧记录")
	}
	want := SigKey(mem)
	if rec.Extra["auto_sig"] != want || rec.Extra["auto_try_sig"] != want {
		t.Fatalf("同签名下旧文本基线也应迁移：%v / %v", rec.Extra["auto_sig"], rec.Extra["auto_try_sig"])
	}
	if !dirty[TrackID(path)] {
		t.Fatal("基线迁移后必须标脏，否则无法落库")
	}
}
