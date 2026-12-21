package library

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func TestSortedTrackKeysOrderAndCache(t *testing.T) {
	m := map[string]model.Track{"b": {}, "a": {}, "c": {}}
	k1 := sortedTrackKeys(101, m)
	if len(k1) != 3 || k1[0] != "a" || k1[1] != "b" || k1[2] != "c" {
		t.Fatalf("键未按字典序返回：%v", k1)
	}

	// 同版本、同长度 → 直接复用同一份底层数组
	k2 := sortedTrackKeys(101, m)
	if &k1[0] != &k2[0] {
		t.Fatal("同版本同长度应复用缓存，实际重新排序了")
	}

	// 版本变化 → 必须重建（曲目内容或集合可能已变）
	k3 := sortedTrackKeys(102, m)
	if &k1[0] == &k3[0] {
		t.Fatal("版本变化后仍返回旧缓存")
	}
	if len(k3) != 3 || k3[0] != "a" {
		t.Fatalf("重建结果不对：%v", k3)
	}

	// 版本号相同但长度变了（兜住漏 bump 的写路径）→ 仍必须重建
	m2 := map[string]model.Track{"b": {}, "a": {}}
	k4 := sortedTrackKeys(102, m2)
	if len(k4) != 2 || k4[0] != "a" || k4[1] != "b" {
		t.Fatalf("长度变化后未重建：%v", k4)
	}

	// 空曲库不应 panic
	if got := sortedTrackKeys(103, map[string]model.Track{}); len(got) != 0 {
		t.Fatalf("空曲库应返回空切片：%v", got)
	}
}
