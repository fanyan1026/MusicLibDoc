package store

// 配置快照缓存：解析结果与派生路径策略随同一份快照发布/失效。
// 调用方只读快照，不在缓存对象上就地修改。

import (
	"os"
	"sync"
	"sync/atomic"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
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

// ConfigStringList 只读读取配置里的一个字符串列表字段。命中缓存时直接读取
// 缓存快照中的值并返回独立副本，不克隆整份配置；适合鉴权白名单这类每请求
// 都会调用的只读场景。返回值可安全修改，不会污染缓存。
func ConfigStringList(key string) []string {
	if !ConfigReadFailed() {
		if v, ok := cachedConfigValue(key); ok {
			return copyStringList(core.ParseStringList(v))
		}
	}
	return copyStringList(core.ParseStringList(LoadConfig()[key]))
}

// ConfigString 只读读取配置里的一个标量字段，避免调用方为了取单个值而深拷贝
// 整份配置；缓存不可用时回退到 LoadConfig。返回字符串可直接修改，不涉及共享切片。
func ConfigString(key string) string {
	if cfg, ok := cachedConfigReadOnly(); ok {
		return core.Str(cfg[key])
	}
	return core.Str(LoadConfig()[key])
}

// ConfigBool 只读读取一个布尔语义字段（口径与 core.Truthy 一致）。
func ConfigBool(key string) bool {
	if cfg, ok := cachedConfigReadOnly(); ok {
		return core.Truthy(cfg[key])
	}
	return core.Truthy(LoadConfig()[key])
}

// ConfigInt 只读读取一个顶层整数字段，不克隆整份配置；缓存不可用时回退到 LoadConfig。
func ConfigInt(key string) int { return ConfigIntAt(key) }

// ConfigIntAt 按路径读取嵌套整数字段（例如 "jobs", "max_parallel"）。
// 路径经过动态 map 时只读，不修改缓存快照。
func ConfigIntAt(path ...string) int {
	if cfg, ok := cachedConfigReadOnly(); ok {
		return cfgIntAt(cfg, path)
	}
	return cfgIntAt(LoadConfig(), path)
}

// ConfigIntOr 与 ConfigIntAt 类似，但仅当路径缺失或值不是数字时返回 def；
// 显式写入 0 仍返回 0，便于调用方保留原有的范围钳制语义。
func ConfigIntOr(path []string, def int) int {
	if cfg, ok := cachedConfigReadOnly(); ok {
		return cfgIntOr(cfg, path, def)
	}
	return cfgIntOr(LoadConfig(), path, def)
}

// ConfigStringAt 按路径读取嵌套字符串字段，不克隆整份配置。
func ConfigStringAt(path ...string) string {
	v, ok := configPathAny(path...)
	if !ok {
		return ""
	}
	return core.Str(v)
}

// ConfigBoolAt 按路径读取嵌套布尔语义字段（与 core.Truthy 口径一致）。
func ConfigBoolAt(path ...string) bool {
	v, ok := configPathAny(path...)
	if !ok {
		return false
	}
	return core.Truthy(v)
}

// ConfigBoolOr 按路径读取布尔值；路径缺失或不是 bool 时返回 def，保留
// 调用方“只有显式写 bool 才覆盖默认值”的语义。
func ConfigBoolOr(path []string, def bool) bool {
	v, ok := configPathAny(path...)
	if !ok {
		return def
	}
	b, ok := v.(bool)
	if !ok {
		return def
	}
	return b
}

// ConfigStringListAt 按路径读取嵌套字符串列表并返回独立副本。
func ConfigStringListAt(path ...string) []string {
	v, ok := configPathAny(path...)
	if !ok {
		return nil
	}
	return copyStringList(core.ParseStringList(v))
}

// ConfigListClonedAt 按路径读取嵌套列表并返回深拷贝；缓存中的容器共享给
// 多个读方，调用方需要可变结果或跨 goroutine 序列化时必须走这个入口。
func ConfigListClonedAt(path ...string) []interface{} {
	v, ok := configPathAny(path...)
	if !ok {
		return nil
	}
	list := core.AsList(v)
	if len(list) == 0 {
		return nil
	}
	cp := core.CloneObj(Obj{"items": list})
	if cp == nil {
		return nil
	}
	out, _ := cp["items"].([]interface{})
	return out
}

func configPathAny(path ...string) (any, bool) {
	if cfg, ok := cachedConfigReadOnly(); ok {
		return cfgPathValue(cfg, path)
	}
	return cfgPathValue(LoadConfig(), path)
}

func cfgIntAt(cfg Obj, path []string) int {
	cur, ok := cfgPathValue(cfg, path)
	if !ok {
		return 0
	}
	return int(core.NumOr(cur, 0))
}

func cfgIntOr(cfg Obj, path []string, def int) int {
	cur, ok := cfgPathValue(cfg, path)
	if !ok {
		return def
	}
	return int(core.NumOr(cur, float64(def)))
}

func cfgPathValue(cfg Obj, path []string) (any, bool) {
	var cur any = cfg
	for _, key := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		cur, ok = m[key]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

func cachedConfigValue(key string) (any, bool) {
	cfg, ok := cachedConfigReadOnly()
	if !ok {
		return nil, false
	}
	v, ok := cfg[key]
	return v, ok
}

// cachedConfigReadOnly 返回缓存中的配置对象（只读，禁止修改）以及是否命中。
// 仅限 store 包内部只读派生使用；对外仍通过副本或标量访问器暴露。
func cachedConfigReadOnly() (Obj, bool) {
	cfgCacheMu.Lock()
	defer cfgCacheMu.Unlock()
	e := cfgCache
	if e == nil || e.path != cfgPath() || !configFileSig().equal(e.sig) {
		return nil, false
	}
	return e.cfg, true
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

func copyStringList(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func cachedRootPolicy() (*RootPolicy, bool) {
	cfgCacheMu.Lock()
	defer cfgCacheMu.Unlock()
	e := cfgCache
	if e == nil || e.path != cfgPath() || !configFileSig().equal(e.sig) {
		return nil, false
	}
	allowed := loadAllowedSymlinkState()
	if e.rootPolicy == nil || e.allowedVersion != allowed.version {
		// 白名单可能由配置加载/保存或测试钩子单独替换；根列表仍来自同一份
		// 已校验配置快照，只重建策略，不重新读盘或克隆整份配置。
		e.rootPolicy = newRootPolicyWithAllowedSnapshot(
			core.ParseStringList(e.cfg["music_dirs"]), allowed.targets,
		)
		e.allowedVersion = allowed.version
	}
	return e.rootPolicy, true
}

// storeConfigCacheAt 只在「读到的内容」与「读前记下的签名」仍一致时调用，
// 避免把过期内容冠上新签名。路径策略与配置在同一次发布中构建，后续读取不再
// 重复编译根列表与白名单。
func storeConfigCacheAt(cfg Obj, sig configSig) {
	setAllowedSymlinkTargets(core.ParseStringList(cfg["allowed_symlink_dirs"]))
	allowed := loadAllowedSymlinkState()
	policy := newRootPolicyWithAllowedSnapshot(core.ParseStringList(cfg["music_dirs"]), allowed.targets)
	entry := &configCacheEntry{
		path:           cfgPath(),
		sig:            sig,
		cfg:            cfg,
		typed:          ConfigFromObj(cfg),
		rootPolicy:     policy,
		allowedVersion: allowed.version,
	}
	cfgCacheMu.Lock()
	cfgCache = entry
	cfgCacheMu.Unlock()
	configSnapshotVersion.Add(1)
}

func resetConfigCache() {
	cfgCacheMu.Lock()
	cfgCache = nil
	cfgCacheMu.Unlock()
	configSnapshotVersion.Add(1)
}
