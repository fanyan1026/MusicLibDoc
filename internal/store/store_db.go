package store

// 曲库数据库读写与配置只读访问器（CfgBool/CfgStr/MusicDirs…）。
import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// dbCorrupt 表示 tracks.json 读取/解析失败。此时内存里是空库，必须禁止
// 任何自动写盘，否则下一次扫描/保存会把损坏文件覆盖成空库，用户数据永久丢失。
var dbCorrupt atomic.Bool

// DBCorrupt 供上层判断曲库是否处于损坏保护状态。
func DBCorrupt() bool { return dbCorrupt.Load() }

// validateDBShape 校验曲库顶层容易造成静默空数据的结构。只校验类型，不校验
// 业务字段：旧版本可能缺字段，但类型不对时曲目/专辑逻辑会把它当成空 map
// 继续运行，下一次写库就会把原数据覆盖掉。只在 codec 解析边界调用。
func validateDBShape(db Obj) error {
	if len(db) == 0 {
		return fmt.Errorf("曲库内容为空对象")
	}
	rawTracks, ok := db["tracks"]
	if !ok {
		return fmt.Errorf("曲库结构异常：缺少 tracks 字段")
	}
	tracks, ok := rawTracks.(Obj)
	if !ok {
		return fmt.Errorf("曲库结构异常：tracks 字段不是对象")
	}
	// 顶层 tracks 是对象还不够：单个条目的值若是字符串/数组，后续
	// 转成 typed 曲目时会被当成空记录，曲目在界面上等于“消失”，直到下次
	// 写库把整条记录彻底覆盖。这里直接把异常条目当作损坏库处理并留档。
	for id, v := range tracks {
		if _, ok := v.(Obj); !ok {
			return fmt.Errorf("曲库结构异常：tracks[%s] 不是对象", id)
		}
	}
	for _, key := range []string{"albums", "album_meta"} {
		if v, ok := db[key]; ok && v != nil {
			if _, good := v.(Obj); !good {
				return fmt.Errorf("曲库结构异常：%s 字段不是对象", key)
			}
		}
	}
	if v, ok := db["orphans"]; ok && v != nil {
		switch v.(type) {
		case []interface{}, []string:
		default:
			return fmt.Errorf("曲库结构异常：orphans 字段不是数组")
		}
	}
	return nil
}

func emptyLibrary() *model.Library {
	// 与旧版空库结构保持一致：albums / album_meta 始终以空表占位，
	// 避免快照往返时这两个顶层键时有时无。
	return &model.Library{
		Tracks:    map[string]model.Track{},
		Albums:    map[string]model.Album{},
		AlbumMeta: map[string]model.Album{},
	}
}

func loadDB() *model.Library {
	lib, err := activeRepo().Load()
	if err == nil {
		fillLrcName(lib)
		return lib
	}
	// 只有「首次启动、库文件不存在」才允许按空库启动。
	if errors.Is(err, ErrRepoNotExist) {
		return emptyLibrary()
	}
	// 其余情况都说明磁盘上的曲库此刻不可信：权限错误、NAS 瞬时 I/O 失败、
	// 文件被锁，或文件读到了但解析失败/结构异常。一律进入写保护，避免
	// 内存空库在后续扫描/保存时把原文件覆盖掉。
	dbCorrupt.Store(true)
	if errors.Is(err, ErrRepoCorrupt) {
		// 解析失败或结构异常：改名留档，避免后续写操作覆盖原始内容。
		repo := activeRepo()
		if corrupt, renErr := repo.BackupCorrupt(); renErr == nil {
			Logf("ERROR", "Library file corrupted or structurally invalid; backed up as "+filepath.Base(corrupt)+"; automatic library writes paused. Run a full scan to recover")
		} else {
			Logf("ERROR", "Library file corrupted or structurally invalid and cannot be renamed for retention: "+renErr.Error()+"; automatic library writes paused. Run a full scan to recover")
		}
	} else {
		// 源文件还在，不要改名；等权限/存储池恢复后重新完整扫描即可解除保护。
		Logf("ERROR", "Failed to read the library file; automatic writes paused: "+err.Error()+"; check data-directory permissions or storage-pool status, then run a full scan")
	}
	return emptyLibrary()
}

// fillLrcName 老库可能没有 lrc_name（2.0.2 早期 inspect 漏写），读入时补上，
// 免得界面/报表空着。两种存储实现共用，避免迁移前后行为不一致。
func fillLrcName(lib *model.Library) {
	if lib == nil {
		return
	}
	for id, t := range lib.Tracks {
		if t.LrcName == "" && t.LrcPath != "" {
			t.LrcName = core.LrcNameOf(t.LrcPath)
			lib.Tracks[id] = t
		}
	}
}

// saveDBUnlocked 落盘。prev 是写前的曲库快照，SQLite 实现据此只写变化的行；
// 传 nil 表示全库替换（完整扫描）。
func saveDBUnlocked(prev, next *model.Library) error {
	if next == nil {
		return fmt.Errorf("新曲库为空，拒绝保存")
	}
	next.Rev = time.Now().UnixMilli()
	next.Updated = time.Now().Unix()
	return activeRepo().Save(prev, next)
}

func CfgBool(cfg Obj, key string) bool {
	v, _ := cfg[key].(bool)
	return v
}

func MusicDirs(cfg Obj) []string {
	var out []string
	switch v := cfg["music_dirs"].(type) {
	case []interface{}:
		for _, x := range v {
			if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
	case []string:
		out = v
	case string:
		// 老版本/手改配置可能把目录写成单个字符串，兼容一下免得目录"消失"。
		if strings.TrimSpace(v) != "" {
			out = []string{v}
			warnCfgType("music_dirs", "数组", "字符串")
		}
	}
	return out
}

func ExcludeDirs(cfg Obj) map[string]bool {
	m := map[string]bool{}
	switch v := cfg["exclude_dirs"].(type) {
	case []interface{}:
		for _, x := range v {
			if s, ok := x.(string); ok {
				m[s] = true
			}
		}
	case []string:
		for _, s := range v {
			m[s] = true
		}
	}
	return m
}
