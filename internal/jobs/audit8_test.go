package jobs

import (
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
)

// exclude_dirs 变化必须能改变签名，否则 watch 会话不会重建。
func TestExcludeSigChanges(t *testing.T) {
	a := map[string]any{"exclude_dirs": []interface{}{"tmp", "备份"}}
	b := map[string]any{"exclude_dirs": []interface{}{"tmp"}}
	c := map[string]any{"exclude_dirs": []interface{}{"备份", "tmp"}}
	if excludeSig(a) == excludeSig(b) {
		t.Fatal("新增/减少排除目录后签名应不同")
	}
	if excludeSig(a) != excludeSig(c) {
		t.Fatal("排除目录顺序不应影响签名")
	}
}

// 关闭「核对时跳过纯音乐」后，instrumental 曲目仍要继续核对，
// 而不是直接判 unknown。
func TestVerifySkipInstrumentalToggle(t *testing.T) {
	rec := map[string]any{"id": "t1", "name": "某歌 (Instrumental)"}
	off := checkTrackWithRepo(rec, map[string]any{"verify_skip_instrumental": false}, 5, 2, 0.6, 0.85, library.Tracks)
	if strings.Contains(core.Str(off["detail"]), "按曲目标记跳过") {
		t.Fatalf("关闭跳过后仍在按纯音乐跳过：%v", off["detail"])
	}
	rec2 := map[string]any{"id": "t2", "name": "某歌", "instrumental": true}
	skipped := checkTrackWithRepo(rec2, map[string]any{}, 5, 2, 0.6, 0.85, library.Tracks)
	if !strings.Contains(core.Str(skipped["detail"]), "按曲目标记跳过") {
		t.Fatalf("默认应跳过并注明原因：%v", skipped["detail"])
	}
	notSkipped := checkTrackWithRepo(rec2, map[string]any{"verify_skip_instrumental": false}, 5, 2, 0.6, 0.85, library.Tracks)
	if strings.Contains(core.Str(notSkipped["detail"]), "按曲目标记跳过") {
		t.Fatalf("关闭跳过后不应再标记为纯音乐跳过：%v", notSkipped["detail"])
	}
}
