package repo

// 显式变更集：批量写库的调用方只提交真正改动的行，SQLite 直接按主键 upsert /
// delete，不再对整库做 diffDB 遍历与 DeepEqual 比较。

import (
	"errors"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func (c *Change) ensure() {
	if c.Tracks == nil {
		c.Tracks = map[string]*model.Track{}
	}
	if c.Albums == nil {
		c.Albums = map[string]*model.Album{}
	}
	if c.AlbumMeta == nil {
		c.AlbumMeta = map[string]*model.Album{}
	}
	if c.MetaSet == nil {
		c.MetaSet = map[string]interface{}{}
	}
	if c.DropTables == nil {
		c.DropTables = map[string]bool{}
	}
}

// cloneAlbum 深拷贝一条专辑记录，避免活库与调用方/扫描结果对象共享嵌套切片或 map。
func cloneAlbum(a model.Album) model.Album {
	return a.Clone()
}

// SetTrack 记录一条曲目新增或更新。id 是曲库里的存储键，正常等于记录 ID；
// 旧库脏数据允许两者不一致，因此显式保留调用方给出的键。删除走 DelTrack。
func (c *Change) SetTrack(id string, rec model.Track) {
	if id == "" {
		id = rec.ID
	}
	c.ensure()
	cp := rec.Clone()
	c.Tracks[id] = &cp
}

// DelTrack 记录删除一条曲目。
func (c *Change) DelTrack(id string) {
	c.ensure()
	c.Tracks[id] = nil
}

func (c *Change) SetAlbum(id string, rec model.Album) {
	c.ensure()
	cp := cloneAlbum(rec)
	c.Albums[id] = &cp
}

func (c *Change) DelAlbum(id string) {
	c.ensure()
	c.Albums[id] = nil
}

func (c *Change) SetAlbumMeta(id string, rec model.Album) {
	c.ensure()
	cp := cloneAlbum(rec)
	c.AlbumMeta[id] = &cp
}

func (c *Change) DelAlbumMeta(id string) {
	c.ensure()
	c.AlbumMeta[id] = nil
}

// SetMeta 记录顶层非表字段更新（stats、orphans、updated 等）。可变容器按
// 深拷贝入库，避免活库与调用方/扫描结果对象共享嵌套切片或 map，杜绝别名污染。
func (c *Change) SetMeta(key string, val interface{}) {
	c.ensure()
	c.MetaSet[key] = model.CloneValue(val)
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

// applyChangeToLib 把变更集应用到一份整库快照上（JSON 仓库副本或内存曲库）。
func applyChangeToLib(lib *model.Library, ch *Change) {
	if lib == nil || ch == nil {
		return
	}
	for kind := range ch.DropTables {
		switch kind {
		case "tracks":
			lib.Tracks = map[string]model.Track{}
		case "albums":
			lib.Albums = nil
		case "album_meta":
			lib.AlbumMeta = nil
		}
	}
	for id, rec := range ch.Tracks {
		if rec == nil {
			delete(lib.Tracks, id)
			continue
		}
		if lib.Tracks == nil {
			lib.Tracks = map[string]model.Track{}
		}
		// SetTrack 已深拷贝并持有独立副本，变更集应用时直接转移所有权；
		// 变更集用完即丢弃，不再重复深拷贝一次。
		lib.Tracks[id] = *rec
	}
	applyAlbumChanges(lib, ch.Albums, false)
	applyAlbumChanges(lib, ch.AlbumMeta, true)
	for k, v := range ch.MetaSet {
		applyLibMeta(lib, k, v)
	}
	for _, k := range ch.MetaDel {
		deleteLibMeta(lib, k)
	}
}

func applyAlbumChanges(lib *model.Library, entries map[string]*model.Album, legacy bool) {
	for id, rec := range entries {
		var tbl map[string]model.Album
		if legacy {
			tbl = lib.AlbumMeta
		} else {
			tbl = lib.Albums
		}
		if rec == nil {
			delete(tbl, id)
			continue
		}
		if tbl == nil {
			tbl = map[string]model.Album{}
		}
		// SetAlbum/SetAlbumMeta 已深拷贝，应用时直接转移所有权，与曲目侧一致。
		tbl[id] = *rec
		if legacy {
			lib.AlbumMeta = tbl
		} else {
			lib.Albums = tbl
		}
	}
}

func applyLibMeta(lib *model.Library, k string, v interface{}) {
	switch k {
	case "stats":
		if m, ok := v.(map[string]any); ok {
			lib.Stats = model.CloneValue(m).(map[string]any)
		} else if v == nil {
			lib.Stats = nil
		} else {
			setLibExtra(lib, k, v)
		}
	case "orphans":
		lib.Orphans = model.OrphansFromAny(v)
	case "updated":
		lib.Updated = int64(core.NumOr(v, 0))
	case "rev":
		lib.Rev = int64(core.NumOr(v, 0))
	default:
		setLibExtra(lib, k, v)
	}
}

func setLibExtra(lib *model.Library, k string, v interface{}) {
	if lib.Extra == nil {
		lib.Extra = map[string]any{}
	}
	lib.Extra[k] = v
}

func deleteLibMeta(lib *model.Library, k string) {
	switch k {
	case "stats":
		lib.Stats = nil
	case "orphans":
		lib.Orphans = nil
	case "updated":
		lib.Updated = 0
	case "rev":
		lib.Rev = 0
	default:
		delete(lib.Extra, k)
	}
}

func saveChangeLocked(ch *Change) error {
	ch.MetaSet["rev"] = time.Now().UnixMilli()
	ch.MetaSet["updated"] = time.Now().Unix()
	if err := activeRepo().SaveChange(currentDB, ch); err != nil {
		if !errors.Is(err, ErrRepoReplaced) {
			return err
		}
		// SQLite 库文件被外部删除/截断/替换后，增量写会返回 ErrRepoReplaced；
		// 若继续报错，之后所有单条写都会永久失败。这里用当前内存曲库 + 本次变更
		// 整库重写一次，成功后清掉 repo 的 needsFullSave 并让后续增量写恢复正常。
		logf("WARN", "曲库 SQLite 文件被外部替换或重建，已用当前内存曲库整库重写恢复："+err.Error())
		next := currentDB.Clone()
		applyChangeToLib(next, ch)
		if serr := activeRepo().Save(nil, next); serr != nil {
			return serr
		}
		applyChangeToLib(currentDB, ch)
		return nil
	}
	applyChangeToLib(currentDB, ch)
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
