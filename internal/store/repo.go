package store

// 曲库持久层的抽象层：内存里保留类型化的 *model.Library 快照，
// Repo 只负责「读入整库」和「按差集增量落盘」，业务代码完全不感知
// 底层是 JSON 文件还是 SQLite。map 形态只在实现里做序列化边界转换。

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"sync"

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
	Load() (*model.Library, error)
	// Save 把 prev→next 的差集落盘。prev 为 nil 表示全库替换。
	Save(prev, next *model.Library) error
	// SaveChange 按显式变更集落盘，不再对整库做差异比较。
	// base 是当前内存里的整库快照：JSON 回退模式要靠它整份重写，SQLite 模式
	// 只按变更集写变化的行，用不到这份快照（实现里显式忽略）。
	SaveChange(base *model.Library, ch *Change) error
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
	Albums    map[string]*model.Album
	AlbumMeta map[string]*model.Album
	MetaSet   map[string]interface{}
	MetaDel   []string
	// DropTables 标记整张主表清空（仅 tracks/albums/album_meta）。
	DropTables map[string]bool
}

func newChange() *Change {
	return &Change{
		Tracks:    map[string]*model.Track{},
		Albums:    map[string]*model.Album{},
		AlbumMeta: map[string]*model.Album{},
		MetaSet:   map[string]interface{}{},
	}
}

func (c *Change) Empty() bool {
	return len(c.Tracks) == 0 && len(c.Albums) == 0 && len(c.AlbumMeta) == 0 &&
		len(c.MetaSet) == 0 && len(c.MetaDel) == 0 && len(c.DropTables) == 0
}

// isTableKey 判断顶层键是否是三张按 id 存的表之一。
func isTableKey(k string) bool {
	switch k {
	case "tracks", "albums", "album_meta":
		return true
	}
	return false
}

// albumChangeMap 取变更集里某张专辑表的目标 map（albums / album_meta 共用一套类型）。
func albumChangeMap(c *Change, kind string) map[string]*model.Album {
	if kind == "albums" {
		return c.Albums
	}
	return c.AlbumMeta
}

// albumLibMap 取整库快照里的专辑表（albums / album_meta）。
func albumLibMap(lib *model.Library, kind string) map[string]model.Album {
	if lib == nil {
		return nil
	}
	if kind == "albums" {
		return lib.Albums
	}
	return lib.AlbumMeta
}

// libraryMeta 把整库里非表字段汇总成顶层键→值的视图，供 diffDB / SQLite
// saveAll 共用。updated / rev 为 0 视为缺省（与 Library.Obj 省略口径一致）。
func libraryMeta(lib *model.Library) map[string]interface{} {
	if lib == nil {
		return map[string]interface{}{}
	}
	out := make(map[string]interface{}, len(lib.Extra)+4)
	for k, v := range lib.Extra {
		out[k] = v
	}
	if lib.Stats != nil {
		out["stats"] = lib.Stats
	}
	if lib.Orphans != nil {
		out["orphans"] = lib.Orphans
	}
	if lib.Updated != 0 {
		out["updated"] = lib.Updated
	}
	if lib.Rev != 0 {
		out["rev"] = lib.Rev
	}
	return out
}

// diffDB 计算 prev→next 的差集。prev 为 nil 时视为全库替换。
func diffDB(prev, next *model.Library) *Change {
	c := newChange()
	if next == nil {
		return c
	}
	diffTracks(c, prev, next)
	diffAlbums(c, prev, next)
	if prev == nil {
		return c
	}
	diffMeta(c, prev, next)
	return c
}

func diffTracks(c *Change, prev, next *model.Library) {
	for id, t := range next.Tracks {
		if prev != nil {
			if pt, existed := prev.Tracks[id]; existed && reflect.DeepEqual(pt, t) {
				continue
			}
		}
		cp := model.TrackFromObj(t.ObjExact())
		c.Tracks[id] = &cp
	}
	if prev == nil {
		return
	}
	for id := range prev.Tracks {
		if _, keep := next.Tracks[id]; !keep {
			c.Tracks[id] = nil
		}
	}
}

func diffAlbums(c *Change, prev, next *model.Library) {
	for _, kind := range []string{"albums", "album_meta"} {
		var pt map[string]model.Album
		if prev != nil {
			pt = albumLibMap(prev, kind)
		}
		nt := albumLibMap(next, kind)
		out := albumChangeMap(c, kind)
		for id, rec := range nt {
			if prev != nil {
				if old, existed := pt[id]; existed && reflect.DeepEqual(old, rec) {
					continue
				}
			}
			cp := cloneAlbum(rec)
			out[id] = &cp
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
}

func diffMeta(c *Change, prev, next *model.Library) {
	nextMeta := libraryMeta(next)
	prevMeta := libraryMeta(prev)
	for k, v := range nextMeta {
		if pv, existed := prevMeta[k]; !existed || !reflect.DeepEqual(pv, v) {
			c.MetaSet[k] = v
		}
	}
	for k := range prevMeta {
		if _, keep := nextMeta[k]; !keep {
			c.MetaDel = append(c.MetaDel, k)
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
	old := currentRepo
	currentRepo = nil
	repoForPath = ""
	repoMu.Unlock()
	// 不在持有 repoMu 时等 Close 的 opMu：Load 的 JSON 降级路径会先持 opMu 再取 repoMu。
	if old != nil {
		_ = old.Close()
	}
}

// activeRepo 按当前 dbFile 取实现。路径变了就重建，保证测试改写全局路径后立即生效。
func activeRepo() Repo {
	repoMu.Lock()
	path := dbPath()
	if currentRepo != nil && repoForPath == path {
		r := currentRepo
		repoMu.Unlock()
		return r
	}
	old := currentRepo
	repoForPath = path
	currentRepo = newRepo(path)
	r := currentRepo
	repoMu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	return r
}

// StoreModeFromEnv 读环境变量：MUSICLIB_STORE=json 时退回单文件 JSON 实现，
// 其余情况（含未设置）一律使用 SQLite。回退开关的意义是：出问题时 SSH 改一行
// 环境变量重启即可切回 JSON 实现，不需要换 fpk。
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
