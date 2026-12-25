package store

// 配置与数据目录：config.json 保存配置，曲库与人工标记存放在 SQLite；
// 旧版 tracks.json 只作为历史数据导入来源，不再作为主存储。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/tagio"
)

var (
	// 路径在正常运行时只由 InitPaths 写一次，但测试会在用例之间反复重设，
	// 此时上一个用例留下的后台任务（扫描补扫、任务收尾通知）可能正好在读，
	// 所以读写统一走 pathsMu，-race 下才站得住。
	pathsMu    sync.RWMutex
	dataDir    string
	logFile    string
	configFile string
	dbFile     string
	muFS       sync.Mutex
)

func dataPath() string {
	pathsMu.RLock()
	defer pathsMu.RUnlock()
	return dataDir
}

func logPath() string {
	pathsMu.RLock()
	defer pathsMu.RUnlock()
	return logFile
}

func cfgPath() string {
	pathsMu.RLock()
	defer pathsMu.RUnlock()
	return configFile
}

// DataDir 返回曲库数据目录，LogFile 返回日志文件路径。
// 供 internal 下的其它包读，store 内部仍用 dataPath/logPath。
func DataDir() string { return dataPath() }

func LogFile() string { return logPath() }

func dbPath() string {
	pathsMu.RLock()
	defer pathsMu.RUnlock()
	return dbFile
}

// 扫描准入的唯一真源在 tagio.Caps；这里只保留派生副本，供 store 内部判断。
var audioExt = tagio.ScanExtensions()

// IsAudioExt 报告 ext 是否为受支持的音频扩展名。
// 生产热路径用它，避免每次调用都构造一份副本。
func IsAudioExt(ext string) bool { return audioExt[ext] }

type Obj = map[string]any

// ReplaceObj 标记「整表替换」的嵌套对象补丁：MergeObj 遇到它时不再逐键递归合并，
// 而是用补丁里的内容覆盖旧对象。地区类别表这类「删掉一行就是真删掉」的映射表要用它，
// 否则 patch 里没出现的旧键会被 MergeObj 原样保留，用户清空后刷新又长回来。
//
// 注意它是定义类型，不是 Obj 的别名：SanitizeConfigPatch 的返回值必须再经过
// MergeObj 才会变回 Obj。直接对未合并的补丁做 .(Obj) 断言会失败并拿到空映射。
type ReplaceObj map[string]interface{}

func InitPaths() {
	var dir string
	if v := os.Getenv(envkeys.TrimPkgVar); v != "" {
		dir = v
	} else {
		exe, _ := os.Executable()
		dir = filepath.Join(filepath.Dir(exe), "data")
	}
	// 先把旧数据目录里尚未落盘的日志刷回旧路径，再切换全局路径。
	// 否则测试（或运行期重新初始化）切换目录时，残留缓冲会被写进新目录，
	// 新日志文件一开始就不为空，轮转判断也会被前一段日志干扰。
	closeLogSink()
	pathsMu.Lock()
	dataDir = dir
	logFile = filepath.Join(dir, "MusicLibDoc.log")
	configFile = filepath.Join(dir, "config.json")
	dbFile = filepath.Join(dir, "tracks.json")
	pathsMu.Unlock()
	// 路径变了，旧的曲库实现（以及它的 SQLite 连接）必须弃用，
	// 否则测试改写 dbFile 之后还会继续读到上一个临时目录。
	ResetRepo()
	configCorrupt.Store(false)
	configCorruptBackup.Store("")
	configReadFailed.Store(false)
	configReadErr.Store("")
	configSnapshotted.Store(false)
	resetConfigCache()
	setAllowedSymlinkTargets(nil)
}

// 类型不符的键会在合并时告警（每个键只报一次），避免"设置项莫名消失"却无日志。
var cfgTypeWarned sync.Map

func warnCfgType(key, want, got string) {
	if _, loaded := cfgTypeWarned.LoadOrStore(key, true); loaded {
		return
	}
	Logf("WARN", "Config key "+key+" has the wrong type (expected "+want+", got "+got+"); kept the original value. Re-save it on the settings page")
}

func kindName(v interface{}) string {
	switch v.(type) {
	case nil:
		return "空"
	case Obj:
		return "对象"
	case []interface{}, []string:
		return "数组"
	case string:
		return "字符串"
	case bool:
		return "布尔"
	case float64, float32, int, int64:
		return "数字"
	}
	return "其他"
}

// MergeObj 把配置补丁叠到旧配置上：嵌套 Obj 递归合并，ReplaceObj 整表替换。
// 配置补丁必须先经过这里再使用；SanitizeConfigPatch 返回的 regions.map/dirs
// 是 ReplaceObj，不是 Obj，直接断言会得到空映射。
func MergeObj(base Obj, over Obj) Obj {
	for k, v := range over {
		if v == nil {
			base[k] = v
			continue
		}
		if rv, ok := v.(ReplaceObj); ok {
			base[k] = Obj(rv)
			continue
		}
		if dv, ok := base[k]; ok {
			_, baseIsObj := dv.(Obj)
			_, overIsObj := v.(Obj)
			if baseIsObj && overIsObj {
				base[k] = MergeObj(dv.(Obj), v.(Obj))
				continue
			}
			if kindName(dv) != kindName(v) {
				warnCfgType(k, kindName(dv), kindName(v))
				// 日志承诺保留原值：补丁类型与当前配置不一致时不能落盘覆盖，
				// 否则错误类型会污染后续读取方（例如把 music_dirs 写成字符串）。
				continue
			}
		}
		base[k] = v
	}
	return base
}

// cfgMu 保护「读配置 → 修改 → 保存」整个周期。atomicWriteMode 里的 muFS
// 只保证单次写盘原子，挡不住两个并发请求各自基于同一旧快照修改后互相覆盖。
var cfgMu sync.Mutex

// UpdateConfig 在锁内完成读-改-写，返回保存错误。所有需要写回配置的路径
// 都应走这里，避免并发写静默丢失更新。
func UpdateConfig(mutate func(cfg Obj) error) error {
	_, err := UpdateConfigWithWarnings(mutate)
	return err
}

// UpdateConfigWithWarnings 与 UpdateConfig 相同，但把「新增音乐目录当前不可写」
// 这类不致命问题返回给调用方，让保存接口能把目录和授权位置直接提示给用户，
// 而不是只写一条 WARN 日志。
func UpdateConfigWithWarnings(mutate func(cfg Obj) error) ([]string, error) {
	if err := configWriteBlockedError(); err != nil {
		return nil, err
	}
	cfgMu.Lock()
	if err := configWriteBlockedError(); err != nil {
		cfgMu.Unlock()
		return nil, err
	}
	cfg := loadConfig(true)
	if err := mutate(cfg); err != nil {
		cfgMu.Unlock()
		return nil, err
	}
	newDirs, err := saveConfigLocked(cfg)
	cfgMu.Unlock()
	if err != nil {
		return nil, err
	}
	// 文件检查放在锁外等待：网络盘 Stat/CreateTemp 可能很慢，
	// 不能让一次保存把其他配置写入（Cookie、密码等）一起堵住。
	return waitDirCheck(newDirs), nil
}

func LoadConfig() Obj {
	return loadConfig(false)
}

// loadConfig 是 LoadConfig 的实现；cfgLocked 表示调用方已经持有 cfgMu
// （UpdateConfigWithWarnings / saveConfigLocked），损坏隔离分支不能再次加锁。
func loadConfig(cfgLocked bool) Obj {
	// 读失败状态不能走缓存短路：权限/磁盘恢复后必须重新读盘才能清除失败状态，
	// 否则 configReadFailed 会一直挂着，所有保存都被拒绝。
	if !ConfigReadFailed() {
		if cfg, ok := cachedConfig(); ok {
			return cfg
		}
	}
	// 读盘到写缓存之间可能被并发保存抢先：SaveConfig 会作废缓存并换掉文件。
	// 若此时把「旧内容」配上「新签名」写进缓存，之后会一直命中旧配置（旧口令、
	// 旧目录都可能继续生效），直到重启。这里先记签名、读完再核对，变了就重读。
	for attempt := 0; attempt < 3; attempt++ {
		sig := configFileSig()
		cfg, stale := readConfigFromDisk(cfgLocked, sig)
		if stale {
			continue
		}
		if ConfigReadFailed() {
			return lastGoodOrFallback(cfg)
		}
		if !configFileSig().equal(sig) {
			continue
		}
		setAllowedSymlinkTargets(core.ParseStringList(cfg["allowed_symlink_dirs"]))
		storeConfigCacheAt(cfg, sig)
		return cloneCfg(cfg)
	}
	sig := configFileSig()
	cfg, _ := readConfigFromDisk(cfgLocked, sig)
	if ConfigReadFailed() {
		return lastGoodOrFallback(cfg)
	}
	setAllowedSymlinkTargets(core.ParseStringList(cfg["allowed_symlink_dirs"]))
	// 返回深拷贝：调用方常拿 LoadConfig 的结果就地改字段再 SaveConfig，
	// 直接返回缓存对象会让这些改动悄悄污染缓存。
	return cloneCfg(cfg)
}

// lastGoodOrFallback 在配置读失败时优先返回同路径的上一次有效缓存，
// 避免一次瞬时 IO/权限错误把内存里的管理员、音乐目录和平台配置直接冲成默认值；
// 没有有效缓存时返回默认配置，但调用方仍可通过 ConfigReadFailed() 识别异常。
func lastGoodOrFallback(fallback Obj) Obj {
	cfgCacheMu.Lock()
	e := cfgCache
	cfgCacheMu.Unlock()
	if e != nil && e.path == cfgPath() {
		return cloneCfg(e.cfg)
	}
	return cloneCfg(fallback)
}

// ---------------- 配置缓存 ----------------
//
// 为什么要有：/api/health 被前端轮询、鉴权、watch 的 30 秒自检、任务线程
// 都会 LoadConfig；每次都真读一遍 config.json，在机械盘/休眠唤醒场景下等于
// 持续产生块层 IO。这里缓存解析结果，命中时零文件读取。
//
// 一致性：每次命中前先 stat 一次（只碰 inode，不读数据块），文件身份、mtime/size
// 任一变化就重读，所以外部手工改文件、同长度同时间戳替换文件、配置被写坏都能
// 立刻发现；SaveConfig 成功后还会显式作废缓存，本进程写的改动下一刻就生效。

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
	path string
	sig  configSig
	cfg  Obj
}

var (
	cfgCacheMu sync.Mutex
	cfgCache   *configCacheEntry
)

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

// storeConfigCacheAt 只在「读到的内容」与「读前记下的签名」仍一致时调用，
// 避免把过期内容冠上新签名。
func storeConfigCacheAt(cfg Obj, sig configSig) {
	setAllowedSymlinkTargets(core.ParseStringList(cfg["allowed_symlink_dirs"]))
	cfgCacheMu.Lock()
	cfgCache = &configCacheEntry{path: cfgPath(), sig: sig, cfg: cfg}
	cfgCacheMu.Unlock()
}

func resetConfigCache() {
	cfgCacheMu.Lock()
	cfgCache = nil
	cfgCacheMu.Unlock()
}

// cloneCfg 深拷贝配置。类型保持原样（不走 JSON 往返），避免把整数变成 float64。
func cloneCfg(src Obj) Obj {
	out := make(Obj, len(src))
	for k, v := range src {
		out[k] = cloneCfgValue(v)
	}
	return out
}

func cloneCfgValue(v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		return cloneCfg(t)
	case []interface{}:
		out := make([]interface{}, len(t))
		for i, e := range t {
			out[i] = cloneCfgValue(e)
		}
		return out
	case []string:
		out := make([]string, len(t))
		copy(out, t)
		return out
	default:
		return v
	}
}

// markRegionTablesForReplace 把磁盘配置里的地区映射表标记为整表替换。
// 只在读取默认配置与磁盘配置合并时使用：默认 map 有完整内置码，
// 逐键合并会把用户已经删掉的码补回来。
func markRegionTablesForReplace(stored Obj) {
	org, ok := stored["organize"].(Obj)
	if !ok {
		return
	}
	reg, ok := org["regions"].(Obj)
	if !ok {
		return
	}
	for _, k := range []string{"map", "dirs"} {
		if v, ok := reg[k].(Obj); ok {
			reg[k] = ReplaceObj(v)
		}
	}
}

// quarantineCorruptConfig 在 cfgMu 内复核并隔离损坏的 config.json。
// 返回 true 表示读完之后文件已被并发保存替换，本次判定作废，调用方需重读。
func quarantineCorruptConfig(cfgLocked bool, path string, raw []byte) bool {
	// 判定、核对文件内容与改名必须在 cfgMu 内一次完成：并发 SaveConfig 可能
	// 已把一份新的有效配置 rename 到 path，不能照着先前读到的坏内容误隔离新文件。
	if !cfgLocked {
		cfgMu.Lock()
		defer cfgMu.Unlock()
	}
	cur, rerr := os.ReadFile(path) // #nosec G304 -- 固定配置文件路径
	if rerr != nil || string(cur) != string(raw) {
		return true
	}
	backup := fmt.Sprintf("%s.corrupt-%d", path, time.Now().Unix())
	configCorrupt.Store(true)
	configCorruptBackup.Store("")
	if renameErr := os.Rename(path, backup); renameErr != nil {
		Logf("WARN", "Config file corrupted and backup failed: "+renameErr.Error())
	} else {
		configCorruptBackup.Store(backup)
		resetConfigCache()
		Logf("WARN", "Config file corrupted; backed up to "+backup+"; using defaults this time")
	}
	return false
}

// writeConfigSnapshot 用与 config.json 相同的字节刷新最后一份有效快照，
// 供配置损坏时恢复。只允许调用方传入已经确认有效的配置字节。
func writeConfigSnapshot(path string, b []byte) error {
	if len(b) == 0 {
		return nil
	}
	return AtomicWriteMode(path+".lastgood", string(b), 0o600)
}

func readConfigFromDisk(cfgLocked bool, sig configSig) (Obj, bool) {
	cfg := defaultConfig()
	path := cfgPath()
	b, err := os.ReadFile(path) // #nosec G304 -- configFile 是固定私有数据目录下的配置文件
	if err == nil {
		clearConfigReadFailed()
		var stored Obj
		uerr := json.Unmarshal(b, &stored)
		// null / {} 都是合法 JSON 但不是有效配置：按损坏处理，不能静默当默认
		// 配置并覆盖 lastgood 快照，否则用户原有设置与管理员凭据会被悄悄清空。
		if uerr == nil && stored != nil && len(stored) > 0 {
			injectOptInDefaults(stored)
			// 默认配置里有一整套内置国家码。stored 里已经有 map/dirs 时，
			// 这两张表必须以磁盘上的为准，否则用户删掉的码会在每次启动/读配置时
			// 被默认值补回来，保存时的整表替换也等于没生效。
			markRegionTablesForReplace(stored)
			cfg = MergeObj(cfg, stored)
			// 2.3.02 起备份体系下线：老版本 config.json 里的 auto_backup / backup_mode
			// 直接丢弃，不再随保存写回，也不让前端看到已经不存在的开关。
			delete(cfg, "auto_backup")
			delete(cfg, "backup_mode")
			// 进程启动后的第一次成功读取留一份有效快照，供配置损坏时恢复。
			// 不能每次 LoadConfig 都写：登录失败计数等路径会频繁读配置。
			if len(b) > 0 && configSnapshotted.CompareAndSwap(false, true) {
				if snapErr := writeConfigSnapshot(path, b); snapErr != nil {
					Logf("WARN", "Failed to write the valid config snapshot: "+snapErr.Error())
				}
			}
			return cfg, false
		}
		// 损坏的 config.json 不能静默回退默认值：否则用户会以为设置丢了，
		// 下一次保存还会把损坏内容直接覆盖。先留一份带时间戳的副本，并把
		// 损坏状态显式暴露给 HTTP 层，恢复前拒绝首设流程。
		if quarantineCorruptConfig(cfgLocked, path, b) {
			return cfg, true
		}
		return cfg, false
	} else if !os.IsNotExist(err) {
		// 文件存在（或 stat 成功）但读不出来：权限/ACL/EIO 等。绝不能当成
		// 首次启动——缓存默认配置、重建管理员或 SaveConfig 覆盖原文件都会
		// 造成配置与账号丢失。
		setConfigReadFailed(err)
		Logf("WARN", "Failed to read the config file: "+err.Error())
	} else {
		clearConfigReadFailed()
	}
	return cfg, false
}

// configCorrupt 表示 config.json 解析失败、已被改名备份。此时内存里是默认
// 配置（没有管理员凭据），必须把状态暴露给 UI，并在恢复前拒绝首设，否则
// 用户会以为设置和账号被重置，重新设置还会覆盖掉可恢复的备份。
//
// configReadFailed 表示 config.json 读取失败（非 NotExist，例如权限/ACL/EIO）。
// 它与损坏状态分开记录：读失败不能擅自改名/覆盖原文件，也不缓存默认配置；
// 在恢复可读前拒绝首设、写回配置和恢复流程，只允许只读地使用上一次有效缓存。
var (
	configCorrupt       atomic.Bool
	configCorruptBackup atomic.Value // string
	configReadFailed    atomic.Bool
	configReadErr       atomic.Value // string
	configSnapshotted   atomic.Bool
)

func setConfigReadFailed(err error) {
	configReadFailed.Store(true)
	if err != nil {
		configReadErr.Store(err.Error())
	}
}

func clearConfigReadFailed() {
	configReadFailed.Store(false)
	configReadErr.Store("")
}

// ConfigCorrupt 供 HTTP 层判断配置是否处于损坏保护状态。
func ConfigCorrupt() bool { return configCorrupt.Load() }

// ConfigReadFailed 表示配置文件读取失败，启动/首设/保存必须停止在保护状态。
func ConfigReadFailed() bool { return configReadFailed.Load() }

// ConfigReadError 返回最近一次配置读取失败的原始错误文案（可能为空）。
func ConfigReadError() string {
	if v, ok := configReadErr.Load().(string); ok {
		return v
	}
	return ""
}

// ConfigCorruptBackup 返回最近一次损坏备份的绝对路径；备份失败时为空。
func ConfigCorruptBackup() string {
	if v, ok := configCorruptBackup.Load().(string); ok {
		return v
	}
	return ""
}

// ConfigRestoreCandidate 返回默认恢复来源：优先最后一份有效快照，其次损坏备份。
// 损坏备份本身通常不是有效 JSON，需要用户手工修复后才能作为恢复源。
func ConfigRestoreCandidate() string {
	lastGood := cfgPath() + ".lastgood"
	if st, err := os.Stat(lastGood); err == nil && st.Size() > 0 {
		return lastGood
	}
	if p := ConfigCorruptBackup(); p != "" {
		return p
	}
	return ""
}

// RestoreConfigBackup 从 lastgood 或 .corrupt 备份恢复配置。恢复源必须是
// 有效 JSON，且只允许这两个固定位置，避免把任意文件读成配置。
func RestoreConfigBackup(source string) (string, error) {
	cfgMu.Lock()
	defer cfgMu.Unlock()

	lastGood := cfgPath() + ".lastgood"
	corrupt := ConfigCorruptBackup()
	var src string
	switch source {
	case "", "lastgood":
		src = lastGood
		if st, err := os.Stat(src); err != nil || st.Size() == 0 {
			if corrupt == "" {
				return "", core.NewAppError("config_backup_missing", "没有可用的配置备份", nil)
			}
			src = corrupt
		}
	case "corrupt":
		src = corrupt
		if src == "" {
			return "", core.NewAppError("config_corrupt_backup_missing", "没有配置损坏备份", nil)
		}
	default:
		return "", core.NewAppError("config_restore_source_unknown", "未知的恢复来源："+source, model.NoteParams{"source": source})
	}

	b, err := os.ReadFile(src) // #nosec G304 -- src 只可能是 config.json.lastgood 或受控的 .corrupt 路径
	if err != nil {
		return "", core.NewAppError("config_restore_read_failed", "读取恢复源失败："+err.Error(), model.NoteParams{"detail": err.Error()})
	}
	var parsed Obj
	if err := json.Unmarshal(b, &parsed); err != nil {
		return "", core.NewAppError("config_restore_invalid_json", "恢复源不是有效 JSON（"+filepath.Base(src)+"），请先手工修复后再恢复", model.NoteParams{"file": filepath.Base(src)})
	}
	if len(parsed) == 0 {
		return "", core.NewAppError("config_restore_empty", "恢复源是空配置，已拒绝覆盖", nil)
	}
	if err := AtomicWriteMode(cfgPath(), string(b), 0o600); err != nil {
		return "", core.NewAppError("config_restore_write_failed", "写回配置失败："+err.Error(), model.NoteParams{"detail": err.Error()})
	}
	if src != lastGood {
		// 从手工修复的 .corrupt 恢复时同步刷新 .lastgood，避免下一次恢复
		// 又退回更早的旧快照。失败时保持 configSnapshotted=false，让下次有效读取补写。
		if snapErr := writeConfigSnapshot(cfgPath(), b); snapErr != nil {
			Logf("WARN", "Failed to refresh the valid config snapshot after restore: "+snapErr.Error())
			configSnapshotted.Store(false)
		} else {
			configSnapshotted.Store(true)
		}
	} else {
		configSnapshotted.Store(true)
	}
	resetConfigCache()
	setAllowedSymlinkTargets(core.ParseStringList(parsed["allowed_symlink_dirs"]))
	configCorrupt.Store(false)
	configCorruptBackup.Store("")
	clearConfigReadFailed()
	Logf("INFO", "Config restored from backup: "+src)
	return src, nil
}
