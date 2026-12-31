package store

// 配置与数据库的原子落盘（临时文件 + fsync + rename），以及 config.json 与
// config.json.lastgood 的双文件保存事务：两次单文件原子 rename 之间崩溃会留下
// 「新 config + 旧 lastgood」，这里先用 0600 的事务日志把两份内容、SHA-256 与
// generation 固定下来，再依次落盘；启动/首次读盘发现事务日志时幂等重放，
// 日志损坏则进入读失败保护状态。

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/filetx"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/storage"
)

func AtomicWrite(path, data string) error {
	return AtomicWriteMode(path, data, 0o644)
}

// syncDirQuiet 目录 fsync，失败静默：配置写得很频繁，部分文件系统不支持
// 目录 fsync，把这类噪音记进日志只会盖住真正的写入错误。
func syncDirQuiet(path string) {
	d, err := os.Open(path) // #nosec G304 -- path 是调用方刚写入文件的父目录，仅用于目录 fsync
	if err != nil {
		return
	}
	_ = d.Sync() // 目录 fsync 在部分文件系统不可用，失败不影响写入结果
	_ = d.Close()
}

// atomicWriteMode 允许调用方为含敏感字段的文件指定更严格权限；
// config.json 里有 Cookie、SMTP 密码和企业微信 Webhook，必须是 0600。
func AtomicWriteMode(path, data string, mode os.FileMode) error {
	_, err := atomicWriteModeTracked(path, data, mode)
	return err
}

// atomicWriteModeTracked 与 AtomicWriteMode 相同，并返回发布前从已打开临时
// 文件句柄抓取的文件身份。发布用 rename 保留同一 inode/文件索引，调用方可在
// 写后校验失败时用该身份精确判断并清理“仍是本次写入”的新建文件。
func atomicWriteModeTracked(path, data string, mode os.FileMode) (os.FileInfo, error) {
	// 临时文件创建、写入、fsync 在锁外完成（SMB/NFS 上 fsync 可能很慢）；
	// 锁只保护「对齐旧文件属主 + 改名」，保证最终落盘的是一份完整文件。
	st, err := filetx.NewStage(path, filetx.Options{
		SyncDir: true,
		Prepare: func(stage, dst string) error {
			PreserveOwner(stage, dst)
			return nil
		},
	})
	if err != nil {
		return nil, storage.WrapDirWriteError(err, path)
	}
	defer st.Abort()
	if _, err := st.Write([]byte(data)); err != nil {
		return nil, storage.WrapDirWriteError(err, path)
	}
	// chmod 在 exFAT/NTFS/SMB/CIFS 上可能返回 EPERM/EOPNOTSUPP；权限没设上
	// 不应该让整个保存失败（旧代码失败即删临时文件，配置/歌词会写不进去）。
	_ = st.Chmod(mode)
	// rename 前必须真的把内容刷到磁盘：Sync 失败（EIO/ENOSPC）还继续改名，
	// 掉电后可能只剩空文件或半截配置，原文件也已被顶掉。失败就删临时文件保留原文件。
	if err := st.Sync(); err != nil {
		return nil, storage.WrapDirWriteError(err, path)
	}
	// 必须在 Close 前抓句柄身份：关闭后再按路径 Stat 会被并发替换者顶替。
	info, err := st.Info()
	if err != nil {
		return nil, storage.WrapDirWriteError(err, path)
	}
	if err := st.Close(); err != nil {
		return nil, storage.WrapDirWriteError(err, path)
	}
	muFS.Lock()
	defer muFS.Unlock()
	if err := st.Publish(); err != nil {
		return nil, storage.WrapDirWriteError(err, path)
	}
	return info, nil
}

// configWriteBlockedError 在配置处于损坏/读失败保护状态时拒绝写回。
// 损坏时内存里是默认配置、读失败时可能是上一次缓存或默认值，任何保存都
// 可能覆盖掉磁盘上仍可恢复的原配置。
func configWriteBlockedError() error {
	if ConfigCorrupt() {
		return core.NewDetailError("config_corrupt", fmt.Errorf("配置文件损坏，恢复前不能保存配置"), nil)
	}
	if ConfigReadFailed() {
		detail := ConfigReadError()
		if detail == "" {
			detail = "未知读取错误"
		}
		return core.NewDetailError("config_read_failed", fmt.Errorf("读取配置文件失败，保存已停止：%s", detail),
			model.NoteParams{"detail": detail})
	}
	return nil
}

func SaveConfig(cfg Obj) error {
	if err := configWriteBlockedError(); err != nil {
		return err
	}
	cfgMu.Lock()
	newDirs, err := saveConfigLocked(cfg)
	cfgMu.Unlock()
	if err != nil {
		return err
	}
	// 启动/迁移等路径不需要立刻拿到检查结果：入队后立即返回，
	// 由唯一的后台 worker 顺序执行，避免每次保存都新起 goroutine。
	enqueueDirCheck(newDirs, true)
	return nil
}

// saveConfigLocked 要求调用方已持有 cfgMu。只负责落盘与缓存失效，
// 不在这里等目录检查结果。
func saveConfigLocked(cfg Obj) ([]string, error) {
	if err := configWriteBlockedError(); err != nil {
		return nil, err
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		// 以前忽略序列化错误会把 config.json 写成空内容，配置全丢。
		return nil, core.NewDetailError("config_marshal_failed", err, model.NoteParams{"detail": err.Error()})
	}
	// 数据目录被外部清理/迁移后，保存配置不应因为父目录消失而失败；
	// 这里补一次 MkdirAll，权限沿用数据目录的 0750。
	path := cfgPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		// 裸错误只会显示 "mkdir /vol2/...: permission denied"，用户不知道该给
		// 哪个目录授权；这里统一包装成可执行的提示。
		werr := storage.WrapDirWriteErrorDir(err, filepath.Dir(path))
		return nil, core.NewDetailError("config_dir_create_failed", werr, model.NoteParams{"detail": werr.Error()})
	}
	// 目录写权限不再在保存配置时遍历全库探测（大库会把磁盘挨个叫醒）。
	// 只对本次新增（含改动后变成的新路径）的目录做一次单点写检查。
	prevCfg := cachedConfigOrLoadLocked()
	if err := configWriteBlockedError(); err != nil {
		// 读取 prevCfg 时才暴露的损坏/读失败（例如遗留坏事务文件）必须在这里挡住，
		// 不能在保护状态下继续覆盖配置。
		return nil, err
	}
	// config.json 与 .lastgood 通过事务日志成对落盘，避免两次 rename 之间
	// 崩溃留下新 config + 旧快照。快照失败时保留事务文件，下次读盘补写重放。
	snapshotOK, err := commitConfigPair(path, b, b)
	if err != nil {
		return nil, core.NewDetailError("config_write_failed", err, model.NoteParams{"detail": err.Error()})
	}
	configSnapshotted.Store(snapshotOK)
	// 写成功就把缓存作废并同步白名单；两件事在同一临界区完成，避免读者看到
	// 旧缓存配新白名单或新缓存配旧白名单。
	resetConfigCacheWithAllowed(core.ParseStringList(cfg["allowed_symlink_dirs"]))
	// music_dirs 真的变了就把上一次目录体检标记 stale：同进程内刚改完配置
	// 继续显示旧目录列表的体检结果会误导用户。只对目录变化触发，其他字段
	// （比如 cover_cache_max_mb / smtp）不影响体检有效性。
	// music_dirs 或 exclude_dirs 真的变了就把上一次目录体检标记 stale：
	// 体检同时受两者影响，只看 music_dirs 会让排除目录的改动继续显示旧结果。
	if !SameDirProbeInputs(prevCfg, cfg) {
		MarkDirProbeStale()
	}
	return NewMusicDirs(prevCfg, cfg), nil
}

// ---------------- 新增目录写权限检查（单 worker + 有界等待） ----------------

const (
	// 超时后迟到结果最多攒这么多条，防止极端情况下无限增长。
	dirCheckPendingMax = 50
	// worker 被卡死时，排队批次的上限；超过后新保存不再堆积，直接提示未检查。
	dirCheckQueueMax = 64
)

// 检查参数做成变量，便于测试用短超时验证超时/看门狗行为。
var (
	// 保存请求等待检查结果的上限。
	dirCheckWait = 2 * time.Second
	// 单批检查超过这个时长仍未返回，判定 worker 被存储卡死。
	dirCheckStuckAfter = 30 * time.Second
	// 同时允许多少个「已放弃但仍阻塞」的 worker。每个只泄漏一个 goroutine；
	// 达到上限后新保存直接提示不可用，已返回的 worker 会让配额自动恢复。
	dirCheckMaxStuck = 3
	// 检查函数本身，测试可替换。
	dirCheckFn = checkNewMusicDirs
)

type dirCheckBatch struct {
	dirs   []string
	silent bool // 不关心结果（SaveConfig 启动路径），只保留 WARN 日志

	// ready 关闭表示 result 已就绪。不能用「非阻塞 send」通知等待方：
	// 发送方可能抢在接收方 park 之前执行，结果会被误判成超时丢掉。
	mu     sync.Mutex
	result []string
	done   bool
	late   bool // 等待方已超时离开，结果转为 pending 提示
	ready  chan struct{}
}

var (
	dirCheckMu         sync.Mutex
	dirCheckQueue      []*dirCheckBatch
	dirCheckRunning    bool
	dirCheckGen        int // 当前有效 worker 代次；卡死后 +1 让旧 worker 退出
	dirCheckInFlight   *dirCheckBatch
	dirCheckInFlightAt time.Time
	dirCheckAbandoned  int // 已被放弃、goroutine 仍阻塞在 syscall 里的 worker 数
	dirCheckPending    []string
)

func appendDirCheckPendingLocked(msgs []string) {
	room := dirCheckPendingMax - len(dirCheckPending)
	if room <= 0 {
		return
	}
	if len(msgs) > room {
		msgs = msgs[:room]
	}
	dirCheckPending = append(dirCheckPending, msgs...)
}

// failDirCheckQueueLocked 把排队批次标记为「未能执行」：仍在等待的保存请求
// 立即拿到明确原因，不用白等 2 秒超时；已经超时离开的批次转入 pending。
// 调用方需持有 dirCheckMu。
func failDirCheckQueueLocked() {
	const msg = "目录权限检查未能执行：存储长时间无响应，请检查网络盘/存储池后重试"
	for _, b := range dirCheckQueue {
		if b.silent {
			continue
		}
		b.mu.Lock()
		if b.late {
			b.done = true
			b.mu.Unlock()
			appendDirCheckPendingLocked([]string{msg})
			continue
		}
		b.result = []string{msg}
		b.done = true
		b.mu.Unlock()
		close(b.ready)
	}
}

const configTxnVersion = 1

type configTxn struct {
	Version        int    `json:"version"`
	Generation     int64  `json:"generation"`
	ConfigSHA256   string `json:"config_sha256"`
	LastgoodSHA256 string `json:"lastgood_sha256"`
	Config         []byte `json:"config"`
	Lastgood       []byte `json:"lastgood"`
}

var configTxnLastGeneration atomic.Int64

func nextConfigTxnGeneration() int64 {
	for {
		now := time.Now().UnixNano()
		prev := configTxnLastGeneration.Load()
		if now <= prev {
			now = prev + 1
		}
		if configTxnLastGeneration.CompareAndSwap(prev, now) {
			return now
		}
	}
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return fmt.Sprintf("%x", sum)
}

func encodeConfigTxn(configB, lastgoodB []byte) ([]byte, error) {
	if len(configB) == 0 || len(lastgoodB) == 0 {
		return nil, fmt.Errorf("配置事务内容为空")
	}
	tx := configTxn{
		Version:        configTxnVersion,
		Generation:     nextConfigTxnGeneration(),
		ConfigSHA256:   sha256Hex(configB),
		LastgoodSHA256: sha256Hex(lastgoodB),
		Config:         configB,
		Lastgood:       lastgoodB,
	}
	return json.Marshal(tx)
}

func writeConfigTxnFile(txnPath string, configB, lastgoodB []byte) error {
	raw, err := encodeConfigTxn(configB, lastgoodB)
	if err != nil {
		return err
	}
	return AtomicWriteMode(txnPath, string(raw), 0o600)
}

func validateConfigTxnPart(name string, data []byte, wantHash string) error {
	if len(data) == 0 {
		return fmt.Errorf("%s 内容为空", name)
	}
	if !strings.EqualFold(sha256Hex(data), wantHash) {
		return fmt.Errorf("%s SHA-256 校验失败", name)
	}
	var parsed Obj
	if err := json.Unmarshal(data, &parsed); err != nil {
		return fmt.Errorf("%s 不是有效 JSON：%w", name, err)
	}
	if len(parsed) == 0 {
		return fmt.Errorf("%s 不是有效的非空配置对象", name)
	}
	return nil
}

func decodeConfigTxn(raw []byte) (configTxn, error) {
	var tx configTxn
	if err := json.Unmarshal(raw, &tx); err != nil {
		return tx, fmt.Errorf("JSON 解析失败：%w", err)
	}
	if tx.Version != configTxnVersion {
		return tx, fmt.Errorf("不支持的事务版本 %d", tx.Version)
	}
	if tx.Generation <= 0 {
		return tx, fmt.Errorf("事务 generation 无效")
	}
	if err := validateConfigTxnPart("config.json", tx.Config, tx.ConfigSHA256); err != nil {
		return tx, err
	}
	if err := validateConfigTxnPart("config.json.lastgood", tx.Lastgood, tx.LastgoodSHA256); err != nil {
		return tx, err
	}
	return tx, nil
}

func removeConfigTxn(txnPath string) error {
	if err := os.Remove(txnPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	syncDirQuiet(filepath.Dir(txnPath))
	return nil
}

// configMatchesCommittedTxn 判断事务日志有效且 config.json 已经是日志里的配置字节。
// 用于区分「配置本身尚未提交」（必须 fail-closed）与「配置已提交、只是快照补写/清理
// 失败」（仍可安全读取当前配置）。
func configMatchesCommittedTxn(path string) bool {
	raw, err := os.ReadFile(path + ".txn") // #nosec G304 -- 固定私有数据目录下的事务文件
	if err != nil {
		return false
	}
	tx, err := decodeConfigTxn(raw)
	if err != nil {
		return false
	}
	cur, err := os.ReadFile(path) // #nosec G304 -- 固定私有数据目录下的配置文件
	if err != nil {
		return false
	}
	return strings.EqualFold(sha256Hex(cur), tx.ConfigSHA256)
}

// replayConfigTxnIfPresent 在首次读盘/启动时处理遗留事务。
// 校验失败或重放失败均返回错误，由调用方进入只读保护状态，不能用半套配置覆盖。
func replayConfigTxnIfPresent(cfgLocked bool) error {
	path := cfgPath()
	txnPath := path + ".txn"
	if _, err := os.Stat(txnPath); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("检查配置事务文件失败：%w", err)
	}
	if !cfgLocked {
		cfgMu.Lock()
		defer cfgMu.Unlock()
	}
	raw, err := os.ReadFile(txnPath) // #nosec G304 -- 固定私有数据目录下的事务文件
	if os.IsNotExist(err) {
		return nil // 等待锁期间保存流程已完成并删除了事务文件
	}
	if err != nil {
		return fmt.Errorf("读取配置事务文件失败：%w", err)
	}
	tx, err := decodeConfigTxn(raw)
	if err != nil {
		return fmt.Errorf("配置事务文件 %s 无效：%w", filepath.Base(txnPath), err)
	}
	if err := AtomicWriteMode(path, string(tx.Config), 0o600); err != nil {
		return fmt.Errorf("重放 config.json 失败：%w", err)
	}
	if err := AtomicWriteMode(path+".lastgood", string(tx.Lastgood), 0o600); err != nil {
		return fmt.Errorf("重放配置快照失败：%w", err)
	}
	if err := removeConfigTxn(txnPath); err != nil {
		return fmt.Errorf("清理配置事务文件失败：%w", err)
	}
	configSnapshotted.Store(true)
	Logf("INFO", fmt.Sprintf("Replayed pending config transaction (generation %d)", tx.Generation))
	return nil
}

func abortConfigTxn(txnPath string) {
	if err := removeConfigTxn(txnPath); err != nil {
		Logf("WARN", "Failed to remove config transaction journal after aborted save: "+err.Error())
	}
}

// commitConfigPair 通过事务日志成对更新 config.json 与 .lastgood。
// 返回 snapshotOK=false 且 err=nil 表示 config 已写入但 lastgood 失败，
// 事务文件保留待下次读盘重放；err!=nil 表示 config 尚未改变。
func commitConfigPair(configPath string, configB, lastgoodB []byte) (bool, error) {
	txnPath := configPath + ".txn"
	if err := writeConfigTxnFile(txnPath, configB, lastgoodB); err != nil {
		return false, err
	}
	if err := AtomicWriteMode(configPath, string(configB), 0o600); err != nil {
		abortConfigTxn(txnPath)
		return false, err
	}
	if err := AtomicWriteMode(configPath+".lastgood", string(lastgoodB), 0o600); err != nil {
		Logf("WARN", "Failed to refresh the valid config snapshot; transaction journal kept for replay: "+err.Error())
		return false, nil
	}
	if err := removeConfigTxn(txnPath); err != nil {
		Logf("WARN", "Config transaction committed but journal cleanup failed; will replay idempotently: "+err.Error())
	}
	return true, nil
}
