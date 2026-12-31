package jobs

import (
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// 同秒内扫描先取快照、稍后编辑：纳秒时间戳必须能区分“扫描期间并发编辑”。
func TestSameSecondConcurrentEditDetectedByNanosecondTimestamp(t *testing.T) {
	base := time.Unix(1700000000, 0).UnixNano() // 整秒边界
	started := base + 1000                      // 同一秒 +1µs 取快照
	edited := base + 2000                       // 同一秒 +2µs 歌词编辑

	rec := model.Track{ID: "t1"}
	rec.SetEditedAt(edited)
	if !trackTouchedSince(rec, started) {
		t.Fatal("同秒稍后的 EditedAt 应被识别为扫描期间并发编辑")
	}
	if !trackKeepsWhole(rec, model.Track{ID: "t1", LrcPath: rec.LrcPath}, started, map[string]bool{}) {
		t.Fatal("同秒稍后的编辑应整条保留当前记录")
	}
	// 扫描前/同一纳秒的编辑不应命中严格晚于条件。
	rec.SetEditedAt(started)
	if trackTouchedSince(rec, started) || trackKeepsWhole(rec, model.Track{ID: "t1"}, started, nil) {
		t.Fatal("不晚于扫描起点的编辑不应判为并发编辑")
	}
}

// 旧库里的秒级时间戳与新纳秒扫描起点比较时先归一到纳秒，语义保持正确。
func TestLegacySecondTimestampNormalizedAgainstNanoStart(t *testing.T) {
	startedNs := time.Unix(1700000000, 500_000_000).UnixNano()
	legacyNextSecond := int64(1700000001) // 旧记录按秒写入，等于扫描开始后半秒多一点
	rec := model.Track{ID: "t2"}
	rec.SetEditedAt(legacyNextSecond)
	if !trackTouchedSince(rec, startedNs) {
		t.Fatal("旧秒级记录晚于纳秒起点时应判并发编辑")
	}
	if !trackKeepsWhole(rec, model.Track{ID: "t2"}, startedNs, nil) {
		t.Fatal("旧秒级记录晚于纳秒起点时应整条保留")
	}
	legacySameSecond := int64(1700000000)
	rec.SetEditedAt(legacySameSecond)
	if trackTouchedSince(rec, startedNs) {
		t.Fatal("同秒旧记录归一后早于纳秒起点，不应误判并发")
	}
}
