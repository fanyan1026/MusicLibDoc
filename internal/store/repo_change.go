package store

// 显式变更集：批量写库的调用方只提交真正改动的行，SQLite 直接按主键 upsert /
// delete，不再对整库做 diffDB 遍历与 DeepEqual 比较。

import (
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func (c *Change) ensure() {
	if c.Tracks == nil {
		c.Tracks = map[string]*model.Track{}
	}
	if c.Albums == nil {
		c.Albums = map[string]*core.Obj{}
	}
	if c.AlbumMeta == nil {
		c.AlbumMeta = map[string]*core.Obj{}
	}
	if c.MetaSet == nil {
		c.MetaSet = map[string]interface{}{}
	}
	if c.DropTables == nil {
		c.DropTables = map[string]bool{}
	}
}

func changeRecord(rec core.Obj) *core.Obj {
	if rec == nil {
		return nil
	}
	// 用 cloneDBValue 而不是 core.CloneObj：保留 int64 等原始数字类型，避免
	// 一次落盘就把签名里的纳秒时间戳转成 float64 丢精度。
	cp, _ := cloneDBValue(rec).(core.Obj)
	if cp == nil {
		cp = core.Obj{}
	}
	return &cp
}

// SetTrack 记录一条曲目新增或更新；旧 Obj 调用方在边界转成 model.Track。
func (c *Change) SetTrack(id string, rec core.Obj) {
	if rec == nil {
		c.DelTrack(id)
		return
	}
	c.SetTrackModel(model.TrackFromObj(rec))
}

// DelTrack 记录删除一条曲目。
func (c *Change) DelTrack(id string) {
	c.ensure()
	c.Tracks[id] = nil
}

func (c *Change) SetAlbum(id string, rec core.Obj) {
	c.ensure()
	c.Albums[id] = changeRecord(rec)
}

func (c *Change) DelAlbum(id string) {
	c.ensure()
	c.Albums[id] = nil
}

func (c *Change) SetAlbumMeta(id string, rec core.Obj) {
	c.ensure()
	c.AlbumMeta[id] = changeRecord(rec)
}

func (c *Change) DelAlbumMeta(id string) {
	c.ensure()
	c.AlbumMeta[id] = nil
}

// SetMeta 记录顶层非表字段更新（stats、orphans、updated 等）。可变容器按
// 深拷贝入库，避免活库与调用方/扫描结果对象共享嵌套切片或 map，杜绝别名污染。
func (c *Change) SetMeta(key string, val interface{}) {
	c.ensure()
	c.MetaSet[key] = cloneDBValue(val)
	if len(c.MetaDel) > 0 {
		kept := c.MetaDel[:0]
		for _, k := range c.MetaDel {
			if k != key {
				kept = append(kept, k)
			}
		}
		c.MetaDel = kept
	}
}

// DelMeta 记录顶层非表字段删除。
func (c *Change) DelMeta(key string) {
	c.ensure()
	delete(c.MetaSet, key)
	for _, k := range c.MetaDel {
		if k == key {
			return
		}
	}
	c.MetaDel = append(c.MetaDel, key)
}

// DropTable 记录清空整张主表（旧库 albums/album_meta 迁移时使用）。
func (c *Change) DropTable(kind string) {
	if !isTableKey(kind) {
		return
	}
	c.ensure()
	c.DropTables[kind] = true
}

// applyChangeToDB 把变更集应用到一份 DB 对象上（JSON 仓库副本或内存曲库）。
func applyChangeToDB(db core.Obj, ch *Change) {
	if db == nil || ch == nil {
		return
	}
	for kind := range ch.DropTables {
		if isTableKey(kind) {
			delete(db, kind)
		}
	}
	applyTrackChangesToDB(db, ch)
	for _, kind := range []string{"albums", "album_meta"} {
		entries := tableOf(ch, kind)
		if len(entries) == 0 {
			continue
		}
		tbl, _ := db[kind].(core.Obj)
		if tbl == nil {
			needCreate := false
			for _, rec := range entries {
				if rec != nil {
					needCreate = true
					break
				}
			}
			if !needCreate {
				continue
			}
			tbl = core.Obj{}
			db[kind] = tbl
		}
		for id, rec := range entries {
			if rec == nil {
				delete(tbl, id)
				continue
			}
			tbl[id] = *rec
		}
	}
	for k, v := range ch.MetaSet {
		db[k] = v
	}
	for _, k := range ch.MetaDel {
		delete(db, k)
	}
}

func applyTrackChangesToDB(db core.Obj, ch *Change) {
	if len(ch.Tracks) == 0 {
		return
	}
	tbl, _ := db["tracks"].(core.Obj)
	if tbl == nil {
		tbl = core.Obj{}
		db["tracks"] = tbl
	}
	for id, rec := range ch.Tracks {
		if rec == nil {
			delete(tbl, id)
			continue
		}
		tbl[id] = rec.ObjExact()
	}
}

func saveChangeLocked(ch *Change) error {
	ch.MetaSet["rev"] = time.Now().UnixMilli()
	ch.MetaSet["updated"] = time.Now().Unix()
	if err := activeRepo().SaveChange(currentDB, ch); err != nil {
		return err
	}
	applyChangeToDB(currentDB, ch)
	return nil
}

func tableDeleteSQL(kind string) string {
	switch kind {
	case "tracks":
		return `DELETE FROM tracks`
	case "albums":
		return `DELETE FROM albums`
	default:
		return `DELETE FROM album_meta`
	}
}
