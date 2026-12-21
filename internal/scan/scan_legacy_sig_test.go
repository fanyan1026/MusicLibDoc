package scan

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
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
	old := Obj{"lrc_path": lrc, "sig": []interface{}{[]interface{}{0, 0, ""}, fromDB}}

	// 同大小改写内容，再把 mtime 改回原值：只有复用旧 MD5 才能通过。
	if err := os.WriteFile(lrc, []byte("[00:01.00]BBBB"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(lrc, mt, mt); err != nil {
		t.Fatal(err)
	}
	got := LrcSigArrCached(lrc, old)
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
	cfg := Obj{"bi": "std"}
	lrcSig := LrcSigArr(lrc)
	curSig := TrackSig(audio, lrcSig, cfg)
	oldSig := []interface{}{
		[]interface{}{int64(5), mt.Unix()},
		[]interface{}{int64(14), mt.Unix(), lrcSig[2]},
		RulesVer, "std",
	}
	id := TrackID(audio)
	old := Obj{"id": id, "path": audio, "rules": RulesVer, "sig": oldSig, "title": "旧标题"}
	dirty := map[string]bool{}
	c := &trackAnalyzer{cfg: cfg, markDirty: func(id string) { dirty[id] = true }}
	rec := c.reuseOldTrack(scanJob{path: audio}, old, curSig)
	if rec == nil {
		t.Fatal("秒级旧签名应对应未变更文件，必须复用")
	}
	if !SameSig(rec["sig"], curSig) {
		t.Fatalf("复用后应把签名升级为纳秒格式：%v", rec["sig"])
	}
	if coreStr(rec["title"]) != "旧标题" {
		t.Fatalf("复用应保留旧记录字段：%v", rec)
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
	oldDB := Obj{"id": id, "path": audio, "rules": RulesVer, "sig": oldFromDB, "title": "旧标题"}
	if rec := c.reuseOldTrack(scanJob{path: audio}, oldDB, curSig); rec == nil {
		t.Fatal("数据库 float64 旧签名也应能迁移")
	}

	// 文件大小变了就不能再按秒级旧签名复用。
	changed := []interface{}{
		[]interface{}{int64(6), curSig[0].([]interface{})[1]},
		curSig[1], RulesVer, "std",
	}
	if c.reuseOldTrack(scanJob{path: audio}, old, changed) != nil {
		t.Fatal("大小变化的文件不能复用旧签名")
	}
}

func coreStr(v interface{}) string {
	s, _ := v.(string)
	return s
}
