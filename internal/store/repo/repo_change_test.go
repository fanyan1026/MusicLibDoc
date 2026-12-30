package repo

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func TestDbChangeExplicitDeltaModes(t *testing.T) {
	for _, mode := range []string{"", "json"} {
		name := mode
		if name == "" {
			name = "sqlite"
		}
		t.Run(name, func(t *testing.T) {
			withRepo(t, mode)
			v0 := DataVersion()
			if err := DbChange(func(lib *model.Library, ch *Change) {
				ch.SetTrack("t1", codec.TrackFromObj(map[string]any{"id": "t1", "title": "旧", "sig": []interface{}{int64(1700000000123456789)}}))
				ch.SetTrack("t2", codec.TrackFromObj(map[string]any{"id": "t2", "title": "删"}))
				ch.SetAlbum("a1", codec.AlbumFromObj(map[string]any{"name": "专辑"}))
				ch.SetAlbumMeta("legacy", codec.AlbumFromObj(map[string]any{"name": "旧专辑"}))
				ch.SetMeta("note", "keep")
				ch.SetMeta("dropme", 1)
			}); err != nil {
				t.Fatalf("seed: %v", err)
			}
			if DataVersion() <= v0 {
				t.Fatal("写库成功应递增 dataVersion")
			}
			if err := DbChange(func(lib *model.Library, ch *Change) {
				curTrack, ok := lib.Tracks["t1"]
				if !ok {
					t.Fatal("回调应能读到当前曲目")
				}
				cur := codec.Obj(curTrack)
				if sig, ok := cur["sig"].([]interface{}); !ok || len(sig) == 0 || sig[0] != int64(1700000000123456789) {
					t.Fatalf("SetTrack 不应改变 int64 精度：%#v", cur["sig"])
				}
				ch.SetTrack("t1", codec.TrackFromObj(map[string]any{"id": "t1", "title": "新", "n": int64(9007199254740993)}))
				ch.DelTrack("t2")
				ch.DelAlbumMeta("legacy")
				ch.DelMeta("dropme")
				ch.SetMeta("note", "changed")
			}); err != nil {
				t.Fatalf("delta: %v", err)
			}
			if err := DbChange(func(lib *model.Library, ch *Change) {
				ch.DropTable("album_meta")
			}); err != nil {
				t.Fatalf("drop: %v", err)
			}
			DbRead(func(lib *model.Library) {
				tracks := lib.Tracks
				if len(tracks) != 1 || tracks["t1"].Title != "新" {
					t.Fatalf("曲目应只保留更新后的 t1：%#v", tracks)
				}
				if n, ok := codec.Obj(tracks["t1"])["n"].(int64); !ok || n != 9007199254740993 {
					t.Fatalf("内存中 int64 不应被翻转：%#v", codec.Obj(tracks["t1"])["n"])
				}
				if lib.AlbumMeta != nil {
					t.Fatalf("DropTable 应清掉 album_meta：%#v", lib.AlbumMeta)
				}
				if core.Str(lib.Extra["note"]) != "changed" {
					t.Fatalf("SetMeta 未生效：%#v", lib.Extra["note"])
				}
				if _, ok := lib.Extra["dropme"]; ok {
					t.Fatalf("DelMeta 未生效：%#v", lib.Extra["dropme"])
				}
			})
			loaded, err := activeRepo().Load()
			if err != nil {
				t.Fatalf("reload: %v", err)
			}
			tracks := loaded.Tracks
			if len(tracks) != 1 || tracks["t1"].Title != "新" {
				t.Fatalf("落盘后曲目不一致：%#v", tracks)
			}
			if len(loaded.AlbumMeta) > 0 {
				t.Fatalf("落盘后 album_meta 未清掉：%#v", loaded.AlbumMeta)
			}
			if core.Str(loaded.Extra["note"]) != "changed" {
				t.Fatalf("落盘后 meta 不一致：%#v", loaded.Extra["note"])
			}
			if _, ok := loaded.Extra["dropme"]; ok {
				t.Fatalf("落盘后 DelMeta 未生效：%#v", loaded.Extra["dropme"])
			}
		})
	}
}

// TestSetMetaDetachesContainers 验证 SetMeta 对切片/对象做深拷贝：写库后改原始
// 容器不会反向污染内存曲库（与 SetTrack/SetAlbum 的拷贝口径一致）。
func TestSetMetaDetachesContainers(t *testing.T) {
	for _, mode := range []string{"", "json"} {
		withRepo(t, mode)
		orphans := []string{"a.lrc", "b.lrc"}
		cfg := map[string]any{"name": "x", "n": int64(3)}
		if err := DbChange(func(lib *model.Library, ch *Change) {
			ch.SetMeta("orphans", orphans)
			ch.SetMeta("cfg", cfg)
		}); err != nil {
			t.Fatalf("seed: %v", err)
		}
		orphans[0] = "mutated.lrc"
		cfg["name"] = "mutated"
		DbRead(func(lib *model.Library) {
			o := lib.Orphans
			if len(o) != 2 || o[0] != "a.lrc" {
				t.Fatalf("SetMeta 未隔离切片：%#v", o)
			}
			c, _ := lib.Extra["cfg"].(map[string]any)
			if core.Str(c["name"]) != "x" {
				t.Fatalf("SetMeta 未隔离 map：%#v", c)
			}
			if n, ok := c["n"].(int64); !ok || n != 3 {
				t.Fatalf("深拷贝不应翻转 int64：%#v", c["n"])
			}
		})
	}
}
