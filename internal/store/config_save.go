package store

// 配置与数据库的原子落盘（临时文件 + fsync + rename）。
import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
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
	// 用 os.CreateTemp（O_EXCL + 随机后缀）创建同目录临时文件，避免并发写同一
	// 路径时固定纳秒名撞车互相截断，也不能沿用可预测的临时名被抢注。
	// 临时名以点开头并带 .mldtmp，扫描清理/待整理收集据此识别半成品，不会把
	// 崩溃残留当成用户文件或遗漏清扫。
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".mldtmp-*")
	if err != nil {
		return storage.WrapDirWriteError(err, path)
	}
	tmp := f.Name()
	cleanup := func() { _ = os.Remove(tmp) }
	if _, err := f.WriteString(data); err != nil {
		_ = f.Close()
		cleanup()
		return storage.WrapDirWriteError(err, path)
	}
	// chmod 在 exFAT/NTFS/SMB/CIFS 上可能返回 EPERM/EOPNOTSUPP；权限没设上
	// 不应该让整个保存失败（旧代码失败即删临时文件，配置/歌词会写不进去）。
	_ = f.Chmod(mode)
	// rename 前必须真的把内容刷到磁盘：Sync 失败（EIO/ENOSPC）还继续改名，
	// 掉电后可能只剩空文件或半截配置，原文件也已被顶掉。失败就删临时文件保留原文件。
	if err := f.Sync(); err != nil {
		_ = f.Close()
		cleanup()
		return storage.WrapDirWriteError(err, path)
	}
	if err := f.Close(); err != nil {
		cleanup()
		return storage.WrapDirWriteError(err, path)
	}
	// 应用账号（或 root）在用户曲库新建的 .lrc 不能改变原文件属主；保留原文件
	// 所有者，新建文件则继承父目录所有者（无法获取时静默跳过）。
	// 写临时文件与 fsync 放在锁外：这是唯一可能长时间阻塞的一步（SMB/NFS
	// 上一条歌词的 fsync 挂住时，保存设置/改密码不该跟着卡到超时）。CreateTemp
	// 用 O_EXCL 随机后缀保证并发写各自独立；锁只保护「取旧文件属主 + 改名」，
	// 保证最终落盘的是一份完整文件。
	muFS.Lock()
	defer muFS.Unlock()
	PreserveOwner(tmp, path)
	if err := atomicfs.RenameRetry(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return storage.WrapDirWriteError(err, path)
	}
	syncDirQuiet(filepath.Dir(path))
	return nil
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
	// 任务内使用的 cfg 克隆会带一个内部取消上下文标记（普通字符串），
	// 绝不能把它写进 config.json。
	if _, ok := cfg["__mld_request_ctx"]; ok {
		cp := make(Obj, len(cfg))
		for k, v := range cfg {
			if k == "__mld_request_ctx" {
				continue
			}
			cp[k] = v
		}
		cfg = cp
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
	// 写成功就把缓存作废，下一次 LoadConfig 直接读到新内容。
	resetConfigCache()
	setAllowedSymlinkTargets(core.ParseStringList(cfg["allowed_symlink_dirs"]))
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
