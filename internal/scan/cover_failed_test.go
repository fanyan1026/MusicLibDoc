package scan

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// 落盘失败的封面必须从曲目记录里摘掉，否则曲库指向不存在的文件、
// 封面接口一直 404，GC 还会把它当成有效引用保留。
func TestDropFailedEmbeddedCovers(t *testing.T) {
	tracks := model.TracksFromObj([]map[string]any{
		{"id": "1", "cover_embedded_path": "/d/covers/obj/aaa.jpg", "cover_hash": "aaa"},
		{"id": "2", "cover_embedded_path": "/d/covers/obj/bbb.jpg", "cover_hash": "bbb"},
		{"id": "3"},
	})
	if n := DropFailedEmbeddedCovers(tracks, nil); n != 0 {
		t.Fatalf("没有失败路径时不应改动，实际 %d", n)
	}
	n := DropFailedEmbeddedCovers(tracks, map[string]bool{"/d/covers/obj/aaa.jpg": true})
	if n != 1 {
		t.Fatalf("应清掉 1 首失败曲目的封面字段，实际 %d", n)
	}
	if _, ok := tracks[0].Extra["cover_embedded_path"]; ok {
		t.Fatal("失败曲目的 cover_embedded_path 应被删除")
	}
	if _, ok := tracks[0].Extra["cover_hash"]; ok {
		t.Fatal("失败曲目的 cover_hash 应被删除")
	}
	if tracks[1].Extra["cover_hash"] != "bbb" {
		t.Fatal("成功曲目的封面字段不应受影响")
	}
}
