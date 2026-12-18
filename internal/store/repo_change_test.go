package store

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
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
			if err := DbChange(func(db core.Obj, ch *Change) {
				ch.SetTrack("t1", core.Obj{"id": "t1", "title": "旧", "sig": []interface{}{int64(1700000000123456789)}})
				ch.SetTrack("t2", core.Obj{"id": "t2", "title": "删"})
				ch.SetAlbum("a1", core.Obj{"name": "专辑"})
				ch.SetAlbumMeta("legacy", core.Obj{"name": "旧专辑"})
				ch.SetMeta("note", "keep")
				ch.SetMeta("dropme", 1)
			}); err != nil {
				t.Fatalf("seed: %v", err)
			}
			if DataVersion() <= v0 {
				t.Fatal("写库成功应递增 dataVersion")
			}
			if err := DbChange(func(db core.Obj, ch *Change) {
				cur, _ := DbTracks(db)["t1"].(core.Obj)
				if cur == nil {
					t.Fatal("回调应能读到当前曲目")
				}
				if sig, ok := cur["sig"].([]interface{}); !ok || len(sig) == 0 || sig[0] != int64(1700000000123456789) {
					t.Fatalf("SetTrack 不应改变 int64 精度：%#v", cur["sig"])
				}
				ch.SetTrack("t1", core.Obj{"id": "t1", "title": "新", "n": int64(9007199254740993)})
				ch.DelTrack("t2")
				ch.DelAlbumMeta("legacy")
				ch.DelMeta("dropme")
				ch.SetMeta("note", "changed")
			}); err != nil {
				t.Fatalf("delta: %v", err)
			}
			if err := DbChange(func(db core.Obj, ch *Change) {
				ch.DropTable("album_meta")
			}); err != nil {
				t.Fatalf("drop: %v", err)
			}
			DbRead(func(db core.Obj) {
				tracks := DbTracks(db)
				if len(tracks) != 1 || core.Str(tracks["t1"].(core.Obj)["title"]) != "新" {
					t.Fatalf("曲目应只保留更新后的 t1：%#v", tracks)
				}
				if n, ok := tracks["t1"].(core.Obj)["n"].(int64); !ok || n != 9007199254740993 {
					t.Fatalf("内存中 int64 不应被翻转：%#v", tracks["t1"].(core.Obj)["n"])
				}
				if _, ok := db["album_meta"]; ok {
					t.Fatalf("DropTable 应清掉 album_meta：%#v", db["album_meta"])
				}
				if core.Str(db["note"]) != "changed" {
					t.Fatalf("SetMeta 未生效：%#v", db["note"])
				}
				if _, ok := db["dropme"]; ok {
					t.Fatalf("DelMeta 未生效：%#v", db["dropme"])
				}
			})
			loaded, err := activeRepo().Load()
			if err != nil {
				t.Fatalf("reload: %v", err)
			}
			tracks := DbTracks(loaded)
			if len(tracks) != 1 || core.Str(tracks["t1"].(core.Obj)["title"]) != "新" {
				t.Fatalf("落盘后曲目不一致：%#v", tracks)
			}
			if meta, ok := loaded["album_meta"].(core.Obj); ok && len(meta) > 0 {
				t.Fatalf("落盘后 album_meta 未清掉：%#v", meta)
			} else if !ok && loaded["album_meta"] != nil {
				t.Fatalf("落盘后 album_meta 异常：%#v", loaded["album_meta"])
			}
			if core.Str(loaded["note"]) != "changed" {
				t.Fatalf("落盘后 meta 不一致：%#v", loaded["note"])
			}
			if _, ok := loaded["dropme"]; ok {
				t.Fatalf("落盘后 DelMeta 未生效：%#v", loaded["dropme"])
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
		cfg := core.Obj{"name": "x", "n": int64(3)}
		if err := DbChange(func(db core.Obj, ch *Change) {
			ch.SetMeta("orphans", orphans)
			ch.SetMeta("cfg", cfg)
		}); err != nil {
			t.Fatalf("seed: %v", err)
		}
		orphans[0] = "mutated.lrc"
		cfg["name"] = "mutated"
		DbRead(func(db core.Obj) {
			o, _ := db["orphans"].([]string)
			if len(o) != 2 || o[0] != "a.lrc" {
				t.Fatalf("SetMeta 未隔离切片：%#v", o)
			}
			c, _ := db["cfg"].(core.Obj)
			if core.Str(c["name"]) != "x" {
				t.Fatalf("SetMeta 未隔离 map：%#v", c)
			}
			if n, ok := c["n"].(int64); !ok || n != 3 {
				t.Fatalf("深拷贝不应翻转 int64：%#v", c["n"])
			}
		})
	}
}
