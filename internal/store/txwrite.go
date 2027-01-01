package store

// 写入事务：写前在同一个目录留一份原文件副本，写完立即校验；校验不过就用
// 副本还原。副本只活在这个写入窗口里，校验通过马上删除——长期既不占空间、
// 也不产生备份批次。
//
// 它只解决「写完发现文件坏了」，不提供「改完很久想反悔」：事务窗口结束就删留底，
// 长期不保留任何历史副本，也不再做逆向撤销。

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/filetx"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/pathguard"
	storepath "github.com/fanyan1026/MusicLibDoc/internal/store/path"
)

// 会派生事务状态后缀的明细码。门禁会读这两个声明，断言每个
// base + suffix 组合都在 webapp/src/i18n/legacy.ts 里有 @detail/<code> 英文模板。
var txDetailBaseCodes = []string{
	"lrc_readback_io",
	"lrc_write_verify_failed",
	"lrc_write_io",
}

const (
	txDetailRestoredSuffix = "_restored"
	txDetailDeletedSuffix  = "_deleted"
)

func txDerivedDetailCode(code string, restored, deleted bool) string {
	for _, base := range txDetailBaseCodes {
		if code != base {
			continue
		}
		switch {
		case deleted:
			return code + txDetailDeletedSuffix
		case restored:
			return code + txDetailRestoredSuffix
		}
	}
	return code
}

// withTxResult 把事务最终状态挂到 DetailError 的 params 上，同时保留内层
// detail_code。外层 error 文案继续说明“已自动还原/已删除新建文件”，前端
// 既能看到文件最终状态，也能按内层 code 本地化真正原因。
func withTxResult(err error, restored, deleted bool) error {
	de, ok := core.DetailErrorOf(err)
	if !ok {
		return err
	}
	params := model.NoteParams{}
	for k, v := range de.Params {
		params[k] = v
	}
	params["tx_restored"] = restored
	params["tx_deleted"] = deleted
	code := txDerivedDetailCode(de.Code, restored, deleted)
	return core.NewDetailError(code, err, params)
}

func createTxBackup(path string) (*filetx.Backup, error) {
	return filetx.NewBackup(path, filetx.BackupOptions{
		Prepare: func(stage string) error {
			PreserveOwner(stage, path)
			return nil
		},
	})
}

// TxWrite 执行一次「留底 → 写入 → 校验 → 失败自动还原」。
// path 不存在（新建文件）时不留底；此时写入失败会删除写了一半的新文件，
// 校验失败则无法还原，错误信息会说明。
func TxWrite(path string, write func() error, verify func(path string) error) error {
	return txWrite(path, func(out *txFileID) error {
		if err := write(); err != nil {
			return err
		}
		if out != nil {
			// 通用回退路径兼容旧实现：写完后按路径抓身份。新建文件优先使用
			// TxWriteAtomic（写前从 staged 句柄抓身份），避免这里的二次 Stat 竞态。
			*out, _ = captureTxFileID(path)
		}
		return nil
	}, verify)
}

// TxWriteAtomic 与 TxWrite 相同，但用 staged 原子写入并返回“从已打开临时文件
// 句柄抓取”的发布后文件身份：写后校验失败清理新建文件时，即使路径在写入后
// 被并发替换，也只会删除本次发布的那一个文件，绝不误删对方文件。
func TxWriteAtomic(path, data string, verify func(path string) error) error {
	return txWrite(path, func(out *txFileID) error {
		info, err := atomicWriteModeTracked(path, data, 0o644)
		if err != nil {
			return err
		}
		if out != nil {
			*out = txFileID{info: info}
		}
		return nil
	}, verify)
}

func txWrite(path string, write func(out *txFileID) error, verify func(path string) error) error {
	// 懒清理同目录的崩溃残留：只读目录、只删超过 1 小时的留底，
	// 不递归、不碰其它目录，按目录节流避免同一批写入反复枚举目录。
	MaybeSweepStaleWriteTemps(filepath.Dir(path))
	backup, err := createTxBackup(path)
	if err != nil {
		return err
	}
	stage := backup.StagePath()
	// 只有在校验通过、或还原成功后才会删掉留底；还原失败时把留底留在原地，
	// 用户还能手工拿它救文件——绝不能把唯一一份原内容一起删掉。
	restored := stage == ""
	if stage != "" {
		defer func() {
			if restored {
				backup.Discard()
			}
		}()
	}

	// 新建文件先独占占位并记下文件身份：失败清理只能删除本次创建的文件，
	// 不能把并发写入者随后原子发布到同路径的文件误删。
	var created txFileID
	if stage == "" {
		f, cerr := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) // #nosec G304 G302 -- path 为调用方校验后的目标文件，曲库/歌词新建文件使用 0644
		if cerr != nil {
			if os.IsExist(cerr) {
				return fmt.Errorf("%w；目标路径已被其他写入者创建：%s", cerr, path)
			}
			return cerr
		}
		// 在关闭句柄前从打开的文件句柄取身份，不按路径二次 Stat：否则 Close 与
		// 身份捕获之间路径若被并发替换，会把对方的文件身份记成自己的。
		created, cerr = captureOpenTxFileID(f)
		if closeErr := f.Close(); closeErr != nil {
			if rmErr := removeNewFileIfOwned(path, created); rmErr != nil {
				if errors.Is(rmErr, errNewFileReplaced) {
					return fmt.Errorf("%w；新建占位文件已被其他写入者替换或身份无法确认，未删除：%s", closeErr, path)
				}
				return fmt.Errorf("%w；新建占位文件清理失败（%s）：%v", closeErr, path, rmErr)
			}
			return closeErr
		}
		if cerr != nil {
			if rmErr := removeNewFileIfOwned(path, created); rmErr != nil {
				if errors.Is(rmErr, errNewFileReplaced) {
					return fmt.Errorf("%w；新建占位文件已被其他写入者替换或身份无法确认，未删除：%s", cerr, path)
				}
				return fmt.Errorf("%w；新建占位文件清理失败（%s）：%v", cerr, path, rmErr)
			}
			return cerr
		}
	}

	var written txFileID
	if werr := write(&written); werr != nil {
		if stage == "" {
			// 新建文件写到一半失败：删掉本次创建的一半文件，避免留下 0 字节/截断的歌词。
			// 删除前校验 inode；路径已被并发写入者替换时保留对方文件并如实报错。
			if rmErr := removeNewFileIfOwned(path, created); rmErr != nil {
				if errors.Is(rmErr, errNewFileReplaced) {
					return fmt.Errorf("%w；写入失败后的新建半成品未删除（%s 已被其他写入者替换）：%v", werr, path, rmErr)
				}
				return fmt.Errorf("%w；且写入失败后的新建半成品删除失败（%s），请手工清理：%v", werr, path, rmErr)
			}
			return werr
		}
		if rerr := backup.Restore(); rerr != nil {
			return fmt.Errorf("%v；自动还原失败（原内容保留在 %s）：%v", werr, stage, rerr)
		}
		restored = true
		return withTxResult(werr, true, false)
	}
	if verify == nil {
		restored = true
		return nil
	}
	if verr := verify(path); verr != nil {
		if stage == "" {
			// 新建文件没有留底可还原。校验失败时文件已经写出来了，不能把
			// 可能内容不对的半成品留在曲库目录里给下一次扫描当正式歌词；
			// 但若路径已被并发写入者替换，只保留对方文件、不越权删除。
			if rmErr := removeNewFileIfOwned(path, written); rmErr != nil {
				// 文件并没有被删掉：tx_deleted 必须为 false，否则前端会按
				// *_deleted 模板误报「已删除新建文件」，实际半成品还留在盘上。
				return withTxResult(fmt.Errorf("写入后校验失败（原文件不存在，无法自动还原；新建文件删除失败，请手工清理 %s）：%w（删除错误：%v）",
					path, verr, rmErr), false, false)
			}
			return withTxResult(fmt.Errorf("写入后校验失败（原文件不存在，无法自动还原；已删除新建文件）：%w", verr), false, true)
		}
		if rerr := backup.Restore(); rerr != nil {
			return fmt.Errorf("写入后校验失败：%v；自动还原失败（原内容保留在 %s）：%v", verr, stage, rerr)
		}
		restored = true
		return withTxResult(fmt.Errorf("写入后校验失败，已自动还原：%w", verr), true, false)
	}
	restored = true
	return nil
}

var errNewFileReplaced = errors.New("目标路径已不是本次创建的文件")

// txFileID 保存从已打开句柄读取的文件身份（Windows 卷序列号+文件索引 /
// Unix dev+ino），后续只通过 os.SameFile 比较。身份必须来自句柄的 f.Stat()，
// 不能先按路径 Stat 再按路径取 DirID：两次路径解析之间文件可能被并发替换。
type txFileID struct {
	info os.FileInfo
}

func captureTxFileID(path string) (txFileID, error) {
	f, err := os.Open(path) // #nosec G304 -- path 为调用方校验后的目标文件
	if err != nil {
		return txFileID{}, err
	}
	defer f.Close()
	return captureOpenTxFileID(f)
}

// captureOpenTxFileID 直接从已打开的句柄读取身份，避免按路径二次解析。
func captureOpenTxFileID(f *os.File) (txFileID, error) {
	info, err := f.Stat()
	if err != nil {
		return txFileID{}, err
	}
	return txFileID{info: info}, nil
}

func (id txFileID) matches(cur os.FileInfo) bool {
	return id.info != nil && os.SameFile(id.info, cur)
}

// removeNewFileIfOwned 只删除与本次创建/写入身份相同的文件；路径不存在视为已清理，
// 路径已被并发写入者替换时返回 errNewFileReplaced 且保留现有文件。
func removeNewFileIfOwned(path string, owned txFileID) error {
	cur, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if !owned.matches(cur) {
		return errNewFileReplaced
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// TxSweepMaxAge 是留底文件的「超龄」门槛。正常写入事务窗口是秒级，进程中途
// 被杀后残留的留底若很快被清扫，同一目录并发写入会在留底阶段失败；放宽到
// 6 小时，既避免长时间占用目录，也把误伤在途写入的窗口压到很低。
const TxSweepMaxAge = 6 * time.Hour

// txStageName 精确匹配留底文件名：.原文件名.mltx-<12 位小写十六进制>。
// 不能只判「以点开头且含 .mltx-」，否则像 .mltx-backup 这种同名前缀的
// 隐藏文件会被当成残骸删掉。
var txStageName = regexp.MustCompile(`^\..+\.mltx-[0-9a-f]{12}$`)

// IsTxStageName 判断文件名是否是 txwrite 的留底文件（.原名.mltx-<12 位十六进制>）。
// 扫描清理残留时复用同一判定，避免误删名字只是含 .mltx- 的普通隐藏文件。
func IsTxStageName(name string) bool {
	return txStageName.MatchString(name)
}

// IsWriteTempName 判断是否是本应用写入事务留下的半成品临时文件。
// 名字必须同时是隐藏的（以 "." 开头），加上这一条，用户自己起的
// x.mldbak.wav 这种正常文件不会被误当成半成品。扫描与待整理收集共用同一判定。
func IsWriteTempName(name string) bool {
	if !strings.HasPrefix(name, ".") {
		return false
	}
	return strings.Contains(name, ".mldtmp") || strings.Contains(name, ".mldbak") ||
		strings.Contains(name, ".mldpart") ||
		// 媒体标签/音频流式改写的 staging 临时文件，以及整理发布/跨盘移动的
		// 临时文件也落在音乐目录里，崩溃后同样属于半成品，扫描清理和待整理
		// 收集必须识别并清掉。
		strings.HasPrefix(name, ".ldtag-") || strings.HasPrefix(name, ".ldtmp-") ||
		strings.HasPrefix(name, ".mldpublish-") || strings.HasPrefix(name, ".mldmove-") ||
		strings.HasPrefix(name, ".songloft-tag-") || strings.HasPrefix(name, ".mld-write-test-")
}

// isSweepableTxTempName 判断能否按超龄残骸直接删除。只覆盖写入事务
// staging 文件；.mldbak-*（覆盖前唯一旧文件备份）和 .mldpart-*（CUE 恢复
// 清单管理的半成品）必须留给各自恢复逻辑，不能按年龄盲删。
func isSweepableTxTempName(name string) bool {
	if IsTxStageName(name) {
		return true
	}
	if !strings.HasPrefix(name, ".") {
		return false
	}
	if strings.HasPrefix(name, ".ldtag-") || strings.HasPrefix(name, ".ldtmp-") ||
		strings.HasPrefix(name, ".mldpublish-") || strings.HasPrefix(name, ".mldmove-") ||
		strings.HasPrefix(name, ".songloft-tag-") || strings.HasPrefix(name, ".mld-write-test-") {
		return true
	}
	return strings.Contains(name, ".mldtmp")
}

const (
	writeTempSweepInterval      = 10 * time.Minute
	writeTempSweepRetryInterval = time.Minute
)

// sweepGate 记录每个目录最近一次清扫结果，按目录独立节流。
// busy 防止同一目录并发重复扫；failed 让失败目录用更短退避重试。
type sweepGate struct {
	mu        sync.Mutex
	last      map[string]time.Time
	busy      map[string]bool
	failed    map[string]bool
	lastPrune time.Time
}

const (
	// sweepGatePruneThreshold 触发过期条目清理的软阈值；达到后按各目录自己的
	// 节流窗口（成功 10 分钟、失败 1 分钟）清掉已过期记录，不再让陈旧条目
	// 挤占仍在窗口内的活跃目录。
	sweepGatePruneThreshold = 2048
	// sweepGateMaxKeys 是极端情况下的内存硬上限，只有清理过期后仍超限才按
	// 最旧记录做 LRU 淘汰，避免无界增长。
	sweepGateMaxKeys = 16384
	// sweepGatePruneInterval 限制超阈值后的过期扫描频率，避免目录很多时每次
	// 写入都全表扫描。
	sweepGatePruneInterval = time.Minute
)

var writeTempSweepGate = sweepGate{
	last:   make(map[string]time.Time),
	busy:   make(map[string]bool),
	failed: make(map[string]bool),
}

// resetWriteTempSweepGate 清空节流状态，供 InitPaths 切换目录及测试隔离使用。
func resetWriteTempSweepGate() {
	writeTempSweepGate.mu.Lock()
	writeTempSweepGate.last = make(map[string]time.Time)
	writeTempSweepGate.busy = make(map[string]bool)
	writeTempSweepGate.failed = make(map[string]bool)
	writeTempSweepGate.lastPrune = time.Time{}
	writeTempSweepGate.mu.Unlock()
}

// pruneExpiredLocked 清掉节流窗口已过的条目。过期条目再被访问本来也
// 会立即重新扫描，提前丢弃不会增加 ReadDir 次数，却能释放表容量给活跃目录。
func (g *sweepGate) pruneExpiredLocked(key string, at time.Time) {
	for k, ts := range g.last {
		if k == key || g.busy[k] {
			continue
		}
		interval := writeTempSweepInterval
		if g.failed[k] {
			interval = writeTempSweepRetryInterval
		}
		if at.Sub(ts) >= interval {
			delete(g.last, k)
			delete(g.failed, k)
		}
	}
	g.lastPrune = at
}

// recordSweepResultLocked 记录目录最近一次清扫结果：超过软阈值时先清理过期
// 条目，只有仍未超过硬上限才按最旧记录做 LRU 淘汰。必须持有 g.mu 调用。
func (g *sweepGate) recordSweepResultLocked(key string, at time.Time, failed bool) {
	g.last[key] = at
	if failed {
		g.failed[key] = true
	} else {
		delete(g.failed, key)
	}
	if len(g.last) > sweepGatePruneThreshold &&
		(g.lastPrune.IsZero() || at.Sub(g.lastPrune) >= sweepGatePruneInterval) {
		g.pruneExpiredLocked(key, at)
	}
	for len(g.last) > sweepGateMaxKeys {
		var oldestKey string
		var oldestAt time.Time
		for k, ts := range g.last {
			if k == key || g.busy[k] {
				continue
			}
			if oldestKey == "" || ts.Before(oldestAt) || (ts.Equal(oldestAt) && k < oldestKey) {
				oldestKey = k
				oldestAt = ts
			}
		}
		if oldestKey == "" {
			break
		}
		delete(g.last, oldestKey)
		delete(g.failed, oldestKey)
	}
}

func sweepGateKey(dir string) string {
	return sweepGateKeyFor(dir, pathguard.CaseInsensitive)
}

func sweepGateKeyFor(dir string, caseInsensitive func(string) bool) string {
	var key string
	if abs, ok := storepath.AbsCleanPath(dir); ok {
		key = abs
	} else {
		key = filepath.Clean(dir)
	}
	// 与 SourceKey/LockPaths 的大小写口径一致：同一目录的不同大小写写法必须落到
	// 同一个节流 key，否则会重复 ReadDir 并更快触发 key 上限。
	if caseInsensitive(key) {
		return strings.ToLower(key)
	}
	return key
}

// MaybeSweepStaleWriteTemps 带节流地清理指定目录里的超龄写入临时文件，不递归。
// 同一目录 10 分钟内只扫描一次；扫描失败退避 1 分钟重试；并发调用只放行一个。
// 供会创建临时文件的写入入口复用，避免只依赖 TxWrite 的目录一直等不到清扫。
func MaybeSweepStaleWriteTemps(dir string) {
	if strings.TrimSpace(dir) == "" {
		return
	}
	key := sweepGateKey(dir)
	g := &writeTempSweepGate
	g.mu.Lock()
	if g.busy[key] {
		g.mu.Unlock()
		return
	}
	if last, ok := g.last[key]; ok {
		interval := writeTempSweepInterval
		if g.failed[key] {
			interval = writeTempSweepRetryInterval
		}
		if time.Since(last) < interval {
			g.mu.Unlock()
			return
		}
	}
	g.busy[key] = true
	g.mu.Unlock()

	var scanErr error
	finished := false
	defer func() {
		g.mu.Lock()
		delete(g.busy, key)
		g.recordSweepResultLocked(key, time.Now(), !finished || scanErr != nil)
		g.mu.Unlock()
	}()
	scanErr = sweepStaleTxInDir(dir)
	finished = true
}

// ldtagCreatedAt 从新格式 .ldtag-t<unixnano>-* 文件名中解析 staging 创建时间。
// 旧格式 / 名称不符合时返回 false，调用方回退到文件 ModTime。
func ldtagCreatedAt(name string) (time.Time, bool) {
	if !strings.HasPrefix(name, ".ldtag-t") {
		return time.Time{}, false
	}
	rest := strings.TrimPrefix(name, ".ldtag-t")
	digits, _, ok := strings.Cut(rest, "-")
	if !ok || digits == "" {
		return time.Time{}, false
	}
	nano, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || nano <= 0 {
		return time.Time{}, false
	}
	return time.Unix(0, nano), true
}

// sweepStaleTxInDir 只清理一个目录里的超龄临时文件，不递归。
// 目录无法枚举时返回错误，供节流门用较短退避重试失败目录。
func sweepStaleTxInDir(dir string) error {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	cutoff := time.Now().Add(-TxSweepMaxAge)
	var firstErr error
	for _, ent := range ents {
		if ent.IsDir() || !isSweepableTxTempName(ent.Name()) {
			continue
		}
		info, err := ent.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		createdAt := info.ModTime()
		if ts, ok := ldtagCreatedAt(ent.Name()); ok {
			createdAt = ts
		}
		if !createdAt.Before(cutoff) {
			continue
		}
		if rmErr := os.Remove(filepath.Join(dir, ent.Name())); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) && firstErr == nil {
			// 删不掉不能当成功：调用方要靠这个错误缩短退避重试，否则 10 分钟
			// 内都不会再清，残骸一直堆到目录里。
			firstErr = rmErr
		}
	}
	return firstErr
}
