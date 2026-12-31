package store

// 配置快照缓存：解析结果与派生路径策略随同一份快照发布/失效。
// 调用方只读快照，不在缓存对象上就地修改。

import (
	"os"
	"sync"
	"sync/atomic"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	storepath "github.com/fanyan1026/MusicLibDoc/internal/store/path"
)

type configSig struct {
	info os.FileInfo // 文件不存在或 stat 失败时为 nil
}

// equal 判断两次 stat 看到的还是不是同一个文件版本：优先比较文件身份
// （inode/卷序列号+文件索引），再比大小与 mtime，避免仅靠 mtime+size 时
// 同长度文件在时间戳分辨率内被替换却命中旧缓存。
func (s configSig) equal(other configSig) bool {
	if s.info == nil || other.info == nil {
		return s.info == nil && other.info == nil
	}
	return os.SameFile(s.info, other.info) &&
		s.info.Size() == other.info.Size() &&
		s.info.ModTime().Equal(other.info.ModTime())
}

type configCacheEntry struct {
	path           string
	sig            configSig
	cfg            Obj
	typed          *Config
	rootPolicy     *RootPolicy
	allowedVersion uint64
}

var (
	cfgCacheMu            sync.Mutex
	cfgCache              *configCacheEntry
	configSnapshotVersion atomic.Uint64
)

// ConfigSnapshotVersion 返回配置快照的单调版本号。派生缓存（如路径策略、
// 目录体检）可据此判断是否需要重建；保存、恢复、外部改文件与白名单变更都会递增。
func ConfigSnapshotVersion() uint64 { return configSnapshotVersion.Load() }

// ConfigFileChanged 只做一次 stat 比较缓存条目签名与当前配置文件，不读盘也不
// 克隆配置；供周期性巡检（如目录监听每 30 秒）在配置未变时跳过整份深拷贝。
func ConfigFileChanged() bool {
	cfgCacheMu.Lock()
	defer cfgCacheMu.Unlock()
	e := cfgCache
	if e == nil || e.path != cfgPath() {
		return true
	}
	return !configFileSig().equal(e.sig)
}

func configFileSig() configSig {
	info, err := os.Stat(cfgPath())
	if err != nil {
		return configSig{}
	}
	return configSig{info: info}
}

func cachedConfig() (Obj, bool) {
	cfgCacheMu.Lock()
	defer cfgCacheMu.Unlock()
	e := cfgCache
	if e == nil || e.path != cfgPath() || !configFileSig().equal(e.sig) {
		return nil, false
	}
	return cloneCfg(e.cfg), true
}

// LoadRootPolicy 返回当前配置对应的路径策略快照。命中缓存时只做一次配置签名
// stat，不克隆整份配置；配置或白名单变化时按同一缓存快照重建策略。
func LoadRootPolicy() *RootPolicy {
	if p, ok := cachedRootPolicy(); ok {
		return p
	}
	cfg := LoadConfig()
	if p, ok := cachedRootPolicy(); ok {
		return p
	}
	// 读盘失败且无可用缓存时 cfg 为默认配置（通常无音乐根），按失败关闭处理；
	// 有 lastgood 时沿用 LoadConfig 返回的上一次有效快照，不额外写缓存。
	return NewRootPolicy(core.ParseStringList(cfg["music_dirs"]))
}

// cachedTypedConfig 返回与当前缓存配置同源的只读类型化快照。
func cachedTypedConfig() (*Config, bool) {
	cfgCacheMu.Lock()
	defer cfgCacheMu.Unlock()
	e := cfgCache
	if e == nil || e.path != cfgPath() || !configFileSig().equal(e.sig) {
		return nil, false
	}
	if e.typed == nil {
		e.typed = ConfigFromObj(e.cfg)
	}
	return e.typed, true
}

func cachedRootPolicy() (*RootPolicy, bool) {
	cfgCacheMu.Lock()
	defer cfgCacheMu.Unlock()
	e := cfgCache
	if e == nil || e.path != cfgPath() || !configFileSig().equal(e.sig) {
		return nil, false
	}
	allowedTargets, allowedVersion := storepath.AllowedSymlinkSnapshot()
	if e.rootPolicy == nil || e.allowedVersion != allowedVersion {
		// 白名单可能由配置加载/保存或测试钩子单独替换；根列表仍来自同一份
		// 已校验配置快照，只重建策略，不重新读盘或克隆整份配置。
		e.rootPolicy = storepath.NewRootPolicyWithResolvedSymlinks(
			core.ParseStringList(e.cfg["music_dirs"]), allowedTargets,
		)
		e.allowedVersion = allowedVersion
	}
	return e.rootPolicy, true
}

// storeConfigCacheAt 只在「读到的内容」与「读前记下的签名」仍一致时发布。
// 文件签名复核、allowed_symlink_dirs 同步、路径策略构建与缓存发布全部在
// cfgCacheMu 同一临界区内完成，避免并发保存/恢复把旧白名单配新缓存发布出去。
func storeConfigCacheAt(cfg Obj, sig configSig) bool {
	cfgCacheMu.Lock()
	defer cfgCacheMu.Unlock()
	if !configFileSig().equal(sig) {
		return false
	}
	storepath.SetAllowedSymlinkTargets(core.ParseStringList(cfg["allowed_symlink_dirs"]))
	allowedTargets, allowedVersion := storepath.AllowedSymlinkSnapshot()
	policy := storepath.NewRootPolicyWithResolvedSymlinks(core.ParseStringList(cfg["music_dirs"]), allowedTargets)
	entry := &configCacheEntry{
		path:           cfgPath(),
		sig:            sig,
		cfg:            cfg,
		typed:          ConfigFromObj(cfg),
		rootPolicy:     policy,
		allowedVersion: allowedVersion,
	}
	cfgCache = entry
	configSnapshotVersion.Add(1)
	return true
}

func resetConfigCache() {
	cfgCacheMu.Lock()
	cfgCache = nil
	cfgCacheMu.Unlock()
	configSnapshotVersion.Add(1)
}

// resetConfigCacheWithAllowed 在同一临界区作废缓存并同步白名单，供保存/恢复使用。
func resetConfigCacheWithAllowed(dirs []string) {
	cfgCacheMu.Lock()
	cfgCache = nil
	storepath.SetAllowedSymlinkTargets(dirs)
	cfgCacheMu.Unlock()
	configSnapshotVersion.Add(1)
}
