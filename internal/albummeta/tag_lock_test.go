package albummeta

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// 重新匹配专辑不能把 tag_locked 弄丢：锁的是标签，不是匹配结果。
// 以前 MergeResolvedAlbumChanges 只在 manual && name != "" 时保留旧记录，
// 仅设了 tag_locked 的专辑被强制重新匹配后锁字段消失，随后自动刮削
// 会直接覆盖用户手工改过的标签，且没有任何提示。
func TestMergeResolvedAlbumChangesKeepsTagLock(t *testing.T) {
	cur := map[string]any{
		"a1": map[string]any{"name": "手工专辑名", "manual": false, "tag_locked": true, "tag_lock_reason": "手改过"},
	}
	changed := map[string]any{
		"a1": map[string]any{"name": "平台专辑名", "source": "网易云", "id": "9", "state": "auto"},
	}
	items := map[string]any{}
	MergeResolvedAlbumChanges(cur, changed, items)
	got, _ := cur["a1"].(map[string]any)
	if got == nil {
		t.Fatal("合并后应保留专辑记录")
	}
	if b, _ := got["tag_locked"].(bool); !b {
		t.Fatalf("tag_locked 丢失：%v", got)
	}
	if s := core.Str(got["name"]); s != "手工专辑名" {
		t.Fatalf("锁定的专辑名不应被覆盖，得到 %q", s)
	}
	if s := core.Str(items["a1"]); s != "手工专辑名" {
		t.Fatalf("汇总里的专辑名应与保留的一致，得到 %q", s)
	}
}
