package app

// 应用服务层：HTTP 只做「读参数、写响应」，用例编排在这里收口。
//
// 按域拆成 8 个窄服务（Catalog/Tracks/Lyrics/Organize/Intake/Media/Config/Diag），
// 共享仓储访问由 serviceCore 提供；视图 DTO 与纯投影/脱敏在 internal/readmodel，
// 视图构建与缓存留在 CatalogService。HTTP handler 通过 s.appSvc().<Service>.<Method>
// 调用，不再调用 app 包级命令函数。入口与依赖清单见 docs/APP_API.md。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/readmodel"
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// Service 是应用服务组合根：按用例持有窄服务，各自只暴露本域状态与方法。
// 必须经 New/NewWithTracks 构造，避免零值缺少共享仓储与子服务。
type Service struct {
	Catalog  *CatalogService
	Tracks   *TracksService
	Lyrics   *LyricsService
	Organize *OrganizeService
	Intake   *IntakeService
	Media    *MediaService
	Config   *ConfigService
	Diag     *DiagService
	core     *serviceCore
}

// serviceCore 是各用例服务共享的曲目仓储访问口，避免子服务互相持有整个 Service。
type serviceCore struct {
	tracks library.TrackRepository
}

func (c *serviceCore) repo() library.TrackRepository {
	if c == nil || c.tracks == nil {
		return library.Tracks
	}
	return c.tracks
}

// CatalogService：曲库/专辑/曲目读模型、统计与投影缓存。
type CatalogService struct {
	*serviceCore
	lib libCache
	// albumIdx 按曲库 revision 缓存专辑 id 索引，单专辑读取不再线性扫描。
	albumMu  sync.Mutex
	albumRev string
	albumIdx map[string]map[string]any
}

// TracksService：曲目标记、标签编辑与专辑元数据写用例。
type TracksService struct {
	*serviceCore
	catalog *CatalogService
}

// LyricsService：歌词预览、编辑、保存、偏移与候选选择用例。
type LyricsService struct {
	*serviceCore
}

// OrganizeService：CUE 预览、整理预览缓存与整理后索引增量同步用例。
type OrganizeService struct {
	*serviceCore
	organizePreview organizePreviewCacheState
}

// IntakeService：最近入库读取、撤销/忽略/确认/移动、账本维护与入库整理标签用例。
type IntakeService struct {
	*serviceCore
}

// MediaService：封面缓存 GC、播放缓存、无损检测与频谱用例。
type MediaService struct {
	*serviceCore
	spectrumMu    sync.Mutex
	spectrumCache map[string]SpectrumResponse
	spectrumOrder []string
	spectroOnce   sync.Once
	spectroSem    chan struct{}
}

// ConfigService：配置保存/恢复、地区规则与通知测试用例。
type ConfigService struct {
	*serviceCore
}

// DiagService：诊断、目录探测、日志与平台/Cookie 探测用例。
type DiagService struct {
	*serviceCore
}

// New 造一个服务组合实例；httpapi 的 Server 持有一个，测试可以各造各的。
func New() *Service { return NewWithTracks(library.Tracks) }

// NewWithTracks 用指定仓储造服务；Runtime 注入和测试隔离走这个入口。
func NewWithTracks(tracks library.TrackRepository) *Service {
	if tracks == nil {
		tracks = library.Tracks
	}
	core := &serviceCore{tracks: tracks}
	catalog := &CatalogService{serviceCore: core}
	return &Service{
		Catalog:  catalog,
		Tracks:   &TracksService{serviceCore: core, catalog: catalog},
		Lyrics:   &LyricsService{serviceCore: core},
		Organize: &OrganizeService{serviceCore: core},
		Intake:   &IntakeService{serviceCore: core},
		Media:    &MediaService{serviceCore: core},
		Config:   &ConfigService{serviceCore: core},
		Diag:     &DiagService{serviceCore: core},
		core:     core,
	}
}

// TrackRepository 返回本组合实例共享的曲目仓储，供 HTTP 层的只读查询与
// 写入辅助复用同一注入源，避免 Server 另存一份仓储后与 App 分叉。
func (s *Service) TrackRepository() library.TrackRepository {
	if s == nil {
		return library.Tracks
	}
	return s.core.repo()
}

// libCache 缓存「最近一次投影结果」。
//
// 投影本身是纯函数，但代价是全库深拷贝：大库首屏每次请求都要复制上千张专辑
// 和它们的艺人子树。曲库没变化（Revision 相同）且视图参数相同，就直接复用同一份。
// 只留一条，避免按 (viewer, skeleton, user) 组合无限增长。
type libCache struct {
	mu      sync.RWMutex
	rev     string
	viewer  bool
	skel    bool
	compact bool
	obj     *readmodel.LibraryView
	// raw 是 HTTP 序列化实际使用的投影结果。HTTP 的 LibraryView.MarshalJSON
	// 直接输出 raw，不读类型化字段；大库首屏若只为响应就构造整套 AlbumView/
	// ArtistView/TrackView，等于白做一遍全库投影。所以 HTTP 只取 raw，类型化
	// 视图在 Go 调用方需要时再从同一份 raw 懒构建。
	raw   map[string]any
	valid bool
}

func (c *libCache) matchesLocked(rev string, viewer, skel, compact bool) bool {
	return c.valid && c.rev == rev && c.viewer == viewer && c.skel == skel && c.compact == compact
}

func (c *libCache) get(rev string, viewer, skel, compact bool) (*readmodel.LibraryView, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.matchesLocked(rev, viewer, skel, compact) || c.obj == nil {
		return nil, false
	}
	return c.obj, true
}

func (c *libCache) getRaw(rev string, viewer, skel, compact bool) (map[string]any, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.matchesLocked(rev, viewer, skel, compact) || c.raw == nil {
		return nil, false
	}
	return c.raw, true
}

func (c *libCache) putRaw(rev string, viewer, skel, compact bool, raw map[string]any) {
	c.mu.Lock()
	c.rev, c.viewer, c.skel, c.compact, c.obj, c.raw, c.valid = rev, viewer, skel, compact, nil, raw, true
	c.mu.Unlock()
}

func (c *libCache) put(rev string, viewer, skel, compact bool, obj *readmodel.LibraryView, raw map[string]any) {
	c.mu.Lock()
	c.rev, c.viewer, c.skel, c.compact, c.obj, c.raw, c.valid = rev, viewer, skel, compact, obj, raw, true
	c.mu.Unlock()
}

// LibraryRevision 返回曲库版本号，用于 ETag 与缓存判定。
func (s *CatalogService) LibraryRevision() string { return store.LibraryCache().Revision() }

// InvalidateLibrary 清掉投影缓存：写库后调用，下一次读会重新投影。
// Revision 变化本身也能让缓存失效，这条用于「Revision 没变但投影必须重算」的
// 兜底，也避免依赖每个写入口是否恰好 Reset 了 LibraryCache。
func (s *CatalogService) InvalidateLibrary() {
	s.lib.mu.Lock()
	s.lib.valid = false
	s.lib.mu.Unlock()
}
