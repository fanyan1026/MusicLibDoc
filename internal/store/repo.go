package store

// 曲库持久层的抽象层：内存里仍保留一份 core.Obj 作为读写载体，
// Repo 只负责「读入整库」和「按差集增量落盘」，业务代码完全不感知
// 底层是 JSON 文件还是 SQLite。这样以后加功能（整理、歌单、统计）
// 只动 store 内部，不必再回头看存储格式。

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

var (
	// ErrRepoNotExist 表示曲库尚未初始化（首次启动），调用方应按空库启动。
	ErrRepoNotExist = errors.New("曲库文件不存在")
	// ErrRepoCorrupt 表示曲库读到了但解析失败或结构异常，调用方应改名留档并进入写保护。
	ErrRepoCorrupt = errors.New("曲库文件损坏或结构异常")
	// ErrRepoReadFail 表示 I/O 失败（权限、存储池离线、文件被锁），原文件仍在，不能改名。
	ErrRepoReadFail = errors.New("曲库文件读取失败")
)

// Repo 是曲库持久层接口。实现必须保证 Save 是原子的：
// 要么整批变更全部落盘，要么一个都不落。
type Repo interface {
	// Name 用于日志和状态展示（json / sqlite）。
	Name() string
	// Load 读入整库。首次启动返回 ErrRepoNotExist。
	Load() (core.Obj, error)
	// Save 把 prev→next 的差集落盘。prev 为 nil 表示全库替换。
	Save(prev, next core.Obj) error
	// SaveChange 按显式变更集落盘，不再对整库做差异比较。
	// base 是当前内存里的整库快照：JSON 回退模式要靠它整份重写，SQLite 模式
	// 只按变更集写变化的行，用不到这份快照（实现里显式忽略）。
	SaveChange(base core.Obj, ch *Change) error
	// BackupCorrupt 把损坏的库文件改名留档，返回留档路径。
	BackupCorrupt() (string, error)
	Close() error
}

// ---------------- 变更差集 ----------------

// Change 描述一次写库要落盘的内容。
// 三张主表按 id 记录增删改（nil 表示删除该条）；
// MetaSet / MetaDel 记录其余顶层字段（updated、rev、stats、orphans 等）。
type Change struct {
	Tracks    map[string]*model.Track
	Albums    map[string]*core.Obj
	AlbumMeta map[string]*core.Obj
	MetaSet   map[string]interface{}
	MetaDel   []string
	// DropTables 标记整张主表清空（仅 tracks/albums/album_meta）。
	DropTables map[string]bool
}

func newChange() *Change {
	return &Change{
		Tracks:    map[string]*model.Track{},
		Albums:    map[string]*core.Obj{},
		AlbumMeta: map[string]*core.Obj{},
		MetaSet:   map[string]interface{}{},
	}
}

func (c *Change) Empty() bool {
	return len(c.Tracks) == 0 && len(c.Albums) == 0 && len(c.AlbumMeta) == 0 &&
		len(c.MetaSet) == 0 && len(c.MetaDel) == 0 && len(c.DropTables) == 0
}

// 三张按 id 存的表。
func tableKeys() []string { return []string{"tracks", "albums", "album_meta"} }

func isTableKey(k string) bool {
	switch k {
	case "tracks", "albums", "album_meta":
		return true
	}
	return false
}

func tableOf(c *Change, kind string) map[string]*core.Obj {
	switch kind {
	case "albums":
		return c.Albums
	default:
		return c.AlbumMeta
	}
}

// objPtr 取 map 的底层指针，用于「同一条记录没被换过」的快速判等。
// UpdateTracks 走的是浅拷贝：未改动的曲目与写前是同一个 map 对象，
// 指针相等即可跳过 DeepEqual（6000 首里只有 1 首真正变过，这一步把
// 差集计算从 ~12ms 降到亚毫秒级）。
func objPtr(v interface{}) uintptr {
	m, ok := v.(core.Obj)
	if !ok || m == nil {
		return 0
	}
	return uintptr(reflect.ValueOf(m).UnsafePointer())
}

// sameValue 比较两个字段是否等价。
// 先比 map 指针（同一对象必然相同），再退回 DeepEqual。
// 依赖约定：写库路径不能原地修改已存在记录的 map（UpdateTracks 的注释
// 已明确这一点），否则指针相同时会被漏判。
func sameValue(a, b interface{}) bool {
	pa, pb := objPtr(a), objPtr(b)
	if pa != 0 && pb != 0 && pa == pb {
		return true
	}
	return reflect.DeepEqual(a, b)
}

// diffDB 计算 prev→next 的差集。prev 为 nil 时视为全库替换。
func diffDB(prev, next core.Obj) *Change {
	c := newChange()
	diffTrackRows(prev, next, c)
	for _, kind := range []string{"albums", "album_meta"} {
		var pt core.Obj
		if prev != nil {
			pt, _ = prev[kind].(core.Obj)
		}
		nt, _ := next[kind].(core.Obj)
		out := tableOf(c, kind)
		for id, v := range nt {
			rec, ok := v.(core.Obj)
			if !ok {
				// 结构异常不该出现在这里（写库前已校验），跳过而不是写坏数据。
				continue
			}
			if prev == nil {
				out[id] = &rec
				continue
			}
			pv, existed := pt[id]
			if !existed || !sameValue(pv, rec) {
				out[id] = &rec
			}
		}
		if prev == nil {
			continue
		}
		for id := range pt {
			if _, keep := nt[id]; !keep {
				out[id] = nil
			}
		}
	}
	if prev == nil {
		return c
	}
	for k, v := range next {
		if isTableKey(k) {
			continue
		}
		pv, existed := prev[k]
		if !existed || !sameValue(pv, v) {
			c.MetaSet[k] = v
		}
	}
	for k := range prev {
		if isTableKey(k) {
			continue
		}
		if _, keep := next[k]; !keep {
			c.MetaDel = append(c.MetaDel, k)
		}
	}
	return c
}

func diffTrackRows(prev, next core.Obj, c *Change) {
	var pt core.Obj
	if prev != nil {
		pt, _ = prev["tracks"].(core.Obj)
	}
	nt, _ := next["tracks"].(core.Obj)
	for id, v := range nt {
		rec, ok := v.(core.Obj)
		if !ok {
			continue
		}
		pv, existed := pt[id]
		if prev == nil || !existed || !sameValue(pv, rec) {
			tr := model.TrackFromObj(rec)
			c.Tracks[id] = &tr
		}
	}
	if prev == nil {
		return
	}
	for id := range pt {
		if _, keep := nt[id]; !keep {
			c.Tracks[id] = nil
		}
	}
}

// ---------------- 实现选择 ----------------

var (
	repoMu      sync.Mutex
	currentRepo Repo
	repoForPath string
)

// ResetRepo 关闭并丢弃当前实现。路径变更（InitPaths / 测试改写 dbFile）后必须调用。
func ResetRepo() {
	repoMu.Lock()
	defer repoMu.Unlock()
	if currentRepo != nil {
		_ = currentRepo.Close()
	}
	currentRepo = nil
	repoForPath = ""
}

// activeRepo 按当前 dbFile 取实现。路径变了就重建，保证测试改写全局路径后立即生效。
func activeRepo() Repo {
	repoMu.Lock()
	defer repoMu.Unlock()
	path := dbPath()
	if currentRepo != nil && repoForPath == path {
		return currentRepo
	}
	if currentRepo != nil {
		_ = currentRepo.Close()
		currentRepo = nil
	}
	repoForPath = path
	currentRepo = newRepo(path)
	return currentRepo
}

// StoreModeFromEnv 读环境变量：MUSICLIB_STORE=json 时退回单文件 JSON 实现，
// 其余情况（含未设置）一律使用 SQLite。回退开关的意义是：出问题时 SSH 改一行
// 环境变量重启即可回到旧实现，不需要换 fpk。
func StoreModeFromEnv() string {
	if strings.ToLower(strings.TrimSpace(os.Getenv(envkeys.MusicLibStore))) == "json" {
		return "json"
	}
	return "sqlite"
}

func newRepo(jsonPath string) Repo {
	if StoreModeFromEnv() == "json" {
		return &jsonRepo{path: jsonPath}
	}
	// 这里只构造、不打开：一旦在构造阶段 sql.Open，空文件会被提前创建，
	// Load 便再也认不出「该把 tracks.json 迁移过来」。
	return &sqliteRepo{jsonPath: jsonPath, path: sqlitePathOf(jsonPath)}
}

// activateJSONFallback 把当前实现换成 JSON。只在 SQLite 因环境原因打不开时使用，
// 属于运行期降级，不是用户选择，所以必须留日志。
func activateJSONFallback(jsonPath string) Repo {
	repoMu.Lock()
	defer repoMu.Unlock()
	r := &jsonRepo{path: jsonPath}
	currentRepo = r
	repoForPath = dbPath()
	Logf("WARN", "SQLite library unavailable; falling back to the JSON implementation")
	return r
}

// sqlitePathOf 把 data/tracks.json 映射成 data/tracks.sqlite，
// 让两种实现共用同一份路径配置。
func sqlitePathOf(jsonPath string) string {
	if strings.HasSuffix(jsonPath, ".json") {
		return strings.TrimSuffix(jsonPath, ".json") + ".sqlite"
	}
	return jsonPath + ".sqlite"
}
