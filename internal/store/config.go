package store

// 配置与数据目录：config.json 保存配置，曲库与人工标记存放在 SQLite；
// 旧版 tracks.json 只作为历史数据导入来源，不再作为主存储。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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
	configSnapshotted.Store(false)
	resetConfigCache()
	closeLogSink()
}

// 日志改成「攒够再写」。
//
// 旧实现每条日志 open/write/close 一次：正常态写得不多，但任务/异常时
// 密集写入会把数据目录所在磁盘反复唤醒。这里先把行攒在内存，
// 每 15 秒或攒够 8KB 才落一次文件，WARN/ERROR 仍然立即落盘，
// 保证排障时关键行不会卡在缓冲里。
//
// 不长期持有文件句柄：Windows 上句柄不关会让目录删不掉（测试用临时目录
// 会直接报错），而且句柄常驻对减少唤醒没有额外收益——真正省的是写入次数。
var (
	logMu      sync.Mutex
	logBuf     bytes.Buffer
	logFlushAt time.Time
)

const (
	logFlushInterval = 15 * time.Second
	logFlushBytes    = 8 << 10
)

// logMaxBytes 是单个日志文件的上限。超过就轮转成同目录的 .1（只保留一份），
// 与 audit.jsonl 的策略保持一致：否则长跑的 NAS 上日志会无限增长，
// 诊断页每次打开都要整份读进内存。变量形式便于测试调小阈值。
var logMaxBytes int64 = 8 << 20

// rotateLogLocked 在文件超过上限时把它挪到 .1；失败不影响本次写入。
// 调用方必须持有 logMu。
func rotateLogLocked(p string) {
	st, err := os.Stat(p)
	if err != nil || st.Size() < logMaxBytes {
		return
	}
	backup := p + ".1"
	_ = os.Remove(backup)
	if err := os.Rename(p, backup); err != nil {
		// 挪不动就继续往原文件写，宁可超限也不要丢日志。
		// 这里持有 logMu，不能调 Logf（会自我死锁），直接往缓冲里补一行。
		logBuf.WriteString(fmt.Sprintf("[%s] [WARN] Failed to rotate the runtime log (continuing to append): %s\n",
			time.Now().Format("2006-01-02 15:04:05"), err.Error()))
	}
}

func flushLogLocked() {
	if logBuf.Len() == 0 {
		logFlushAt = time.Now().Add(logFlushInterval)
		return
	}
	p := logPath()
	if p == "" {
		logBuf.Reset()
		return
	}
	rotateLogLocked(p)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600) // #nosec G304 -- logFile 是进程启动时确定的私有数据目录常量
	if err != nil {
		// 写不了就丢掉这批，避免内存里无限堆积；下次照样能写。
		logBuf.Reset()
		return
	}
	_, _ = f.Write(logBuf.Bytes())
	_ = f.Close()
	logBuf.Reset()
	logFlushAt = time.Now().Add(logFlushInterval)
}

// closeLogSink 落盘并清空日志缓冲，供 initPaths（测试切换数据目录）与退出时调用。
func closeLogSink() {
	logMu.Lock()
	defer logMu.Unlock()
	flushLogLocked()
}

// SyncLogs 主动把日志缓冲刷到文件。进程正常结束前调用一次即可。
func SyncLogs() {
	logMu.Lock()
	flushLogLocked()
	logMu.Unlock()
}

func Logf(level, msg string) {
	logLine("", level, msg)
}

// LogfJob 写任务级运行日志，在级别后附带 [job:<id>]。
// 任务 ID 由任务创建时生成，并发或重启后可以凭它把持久日志里的行归回具体任务；
// jobID 为空时保持原来的日志行格式。
func LogfJob(jobID, level, msg string) {
	logLine(strings.TrimSpace(jobID), level, msg)
}

func logLine(jobID, level, msg string) {
	// 级别统一成大写再比较：调用方写 "warn"/"error" 的几处曾因此不走立即刷盘，
	// 进程被强杀时那几行留在缓冲里丢掉，日志页也按级别分不出来。
	level = strings.ToUpper(strings.TrimSpace(level))
	if level == "" {
		level = "INFO"
	}
	ts := time.Now().Format("2006-01-02 15:04:05")
	var line string
	if jobID != "" {
		line = fmt.Sprintf("[%s] [%s] [job:%s] %s\n", ts, level, jobID, msg)
	} else {
		line = fmt.Sprintf("[%s] [%s] %s\n", ts, level, msg)
	}
	logMu.Lock()
	defer logMu.Unlock()
	logBuf.WriteString(line)
	// WARN/ERROR 立刻落盘；其余按时间或缓冲水位批量刷。
	if level == "WARN" || level == "ERROR" || time.Now().After(logFlushAt) || logBuf.Len() >= logFlushBytes {
		flushLogLocked()
	}
}

// RecoverLog 给后台 goroutine 用：捕获 panic 记 ERROR，不让一个异常把整个进程带走。
// onPanic 在记录之后调用（例如无限循环的 goroutine 需要补一次 sleep，避免刚崩完就空转）。
func RecoverLog(what string, onPanic func()) {
	r := recover()
	if r == nil {
		return
	}
	Logf("ERROR", what+"异常退出："+fmt.Sprint(r))
	if onPanic != nil {
		onPanic()
	}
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
	cfgMu.Lock()
	cfg := LoadConfig()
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
	if cfg, ok := cachedConfig(); ok {
		return cfg
	}
	// 读盘到写缓存之间可能被并发保存抢先：SaveConfig 会作废缓存并换掉文件。
	// 若此时把「旧内容」配上「新签名」写进缓存，之后会一直命中旧配置（旧口令、
	// 旧目录都可能继续生效），直到重启。这里先记签名、读完再核对，变了就重读。
	for attempt := 0; attempt < 3; attempt++ {
		sig := configFileSig()
		cfg := readConfigFromDisk()
		if configFileSig() != sig {
			continue
		}
		storeConfigCacheAt(cfg, sig)
		return cloneCfg(cfg)
	}
	cfg := readConfigFromDisk()
	// 返回深拷贝：调用方常拿 LoadConfig 的结果就地改字段再 SaveConfig，
	// 直接返回缓存对象会让这些改动悄悄污染缓存。
	return cloneCfg(cfg)
}

// ---------------- 配置缓存 ----------------
//
// 为什么要有：/api/health 被前端轮询、鉴权、watch 的 30 秒自检、任务线程
// 都会 LoadConfig；每次都真读一遍 config.json，在机械盘/休眠唤醒场景下等于
// 持续产生块层 IO。这里缓存解析结果，命中时零文件读取。
//
// 一致性：每次命中前先 stat 一次（只碰 inode，不读数据块），mtime/size 变了
// 就重读，所以外部手工改文件、配置被写坏都能立刻发现；SaveConfig 成功后
// 还会显式作废缓存，本进程写的改动下一刻就生效。

type configCacheEntry struct {
	path string
	sig  string // mtime+size；文件不存在时为空串
	cfg  Obj
}

var (
	cfgCacheMu sync.Mutex
	cfgCache   *configCacheEntry
)

func configFileSig() string {
	info, err := os.Stat(cfgPath())
	if err != nil {
		return ""
	}
	return strconv.FormatInt(info.ModTime().UnixNano(), 10) + ":" + strconv.FormatInt(info.Size(), 10)
}

func cachedConfig() (Obj, bool) {
	cfgCacheMu.Lock()
	defer cfgCacheMu.Unlock()
	e := cfgCache
	if e == nil || e.path != cfgPath() || configFileSig() != e.sig {
		return nil, false
	}
	return cloneCfg(e.cfg), true
}

// storeConfigCacheAt 只在「读到的内容」与「读前记下的签名」仍一致时调用，
// 避免把过期内容冠上新签名。
func storeConfigCacheAt(cfg Obj, sig string) {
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

func readConfigFromDisk() Obj {
	cfg := defaultConfig()
	path := cfgPath()
	b, err := os.ReadFile(path) // #nosec G304 -- configFile 是固定私有数据目录下的配置文件
	if err == nil {
		var stored Obj
		if json.Unmarshal(b, &stored) == nil {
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
				if snapErr := AtomicWriteMode(path+".lastgood", string(b), 0o600); snapErr != nil {
					Logf("WARN", "Failed to write the valid config snapshot: "+snapErr.Error())
				}
			}
		} else {
			// 损坏的 config.json 不能静默回退默认值：否则用户会以为设置丢了，
			// 下一次保存还会把损坏内容直接覆盖。先留一份带时间戳的副本，并把
			// 损坏状态显式暴露给 HTTP 层，恢复前拒绝首设流程。
			backup := fmt.Sprintf("%s.corrupt-%d", path, time.Now().Unix())
			configCorrupt.Store(true)
			configCorruptBackup.Store("")
			if renameErr := os.Rename(path, backup); renameErr != nil {
				Logf("WARN", "Config file corrupted and backup failed: "+renameErr.Error())
			} else {
				configCorruptBackup.Store(backup)
				Logf("WARN", "Config file corrupted; backed up to "+backup+"; using defaults this time")
			}
		}
	} else if !os.IsNotExist(err) {
		Logf("WARN", "Failed to read the config file: "+err.Error())
	}
	return cfg
}

// configCorrupt 表示 config.json 解析失败、已被改名备份。此时内存里是默认
// 配置（没有管理员凭据），必须把状态暴露给 UI，并在恢复前拒绝首设，否则
// 用户会以为设置和账号被重置，重新设置还会覆盖掉可恢复的备份。
var (
	configCorrupt       atomic.Bool
	configCorruptBackup atomic.Value // string
	configSnapshotted   atomic.Bool
)

// ConfigCorrupt 供 HTTP 层判断配置是否处于损坏保护状态。
func ConfigCorrupt() bool { return configCorrupt.Load() }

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
	resetConfigCache()
	configCorrupt.Store(false)
	configCorruptBackup.Store("")
	configSnapshotted.Store(true)
	Logf("INFO", "Config restored from backup: "+src)
	return src, nil
}
