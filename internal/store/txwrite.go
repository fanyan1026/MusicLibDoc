package store

// 写入事务：写前在同一个目录留一份原文件副本，写完立即校验；校验不过就用
// 副本还原。副本只活在这个写入窗口里，校验通过马上删除——长期既不占空间、
// 也不产生备份批次。
//
// 它只解决「写完发现文件坏了」，不提供「改完很久想反悔」：事务窗口结束就删留底，
// 长期不保留任何历史副本，也不再做逆向撤销。

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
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

// TxWrite 执行一次「留底 → 写入 → 校验 → 失败自动还原」。
// path 不存在（新建文件）时不留底；此时写入失败会删除写了一半的新文件，
// 校验失败则无法还原，错误信息会说明。
func TxWrite(path string, write func() error, verify func(path string) error) error {
	// 懒清理同目录的崩溃残留：只读目录、只删超过 1 小时的留底，
	// 不递归、不碰其它目录，按目录节流避免同一批写入反复枚举目录。
	MaybeSweepStaleWriteTemps(filepath.Dir(path))
	stage, err := stageCopy(path)
	if err != nil {
		return err
	}
	// 只有在校验通过、或还原成功后才会删掉留底；还原失败时把留底留在原地，
	// 用户还能手工拿它救文件——绝不能把唯一一份原内容一起删掉。
	restored := stage == ""
	if stage != "" {
		defer func() {
			if restored {
				_ = os.Remove(stage)
			}
		}()
	}

	if werr := write(); werr != nil {
		if stage == "" {
			// 新建文件写到一半失败：删掉半成品，避免留下 0 字节/截断的歌词。
			// 删除失败（占用/权限）要如实并入错误，不能声称已经清理干净。
			if rmErr := os.Remove(path); rmErr != nil && !os.IsNotExist(rmErr) {
				return fmt.Errorf("%w；且写入失败后的新建半成品删除失败（%s），请手工清理：%v", werr, path, rmErr)
			}
			return werr
		}
		if rerr := restoreFile(stage, path); rerr != nil {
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
			// 可能内容不对的半成品留在曲库目录里给下一次扫描当正式歌词。
			if rmErr := os.Remove(path); rmErr != nil && !os.IsNotExist(rmErr) {
				// 文件并没有被删掉：tx_deleted 必须为 false，否则前端会按
				// *_deleted 模板误报「已删除新建文件」，实际半成品还留在盘上。
				return withTxResult(fmt.Errorf("写入后校验失败（原文件不存在，无法自动还原；新建文件删除失败，请手工清理 %s）：%w（删除错误：%v）",
					path, verr, rmErr), false, false)
			}
			return withTxResult(fmt.Errorf("写入后校验失败（原文件不存在，无法自动还原；已删除新建文件）：%w", verr), false, true)
		}
		if rerr := restoreFile(stage, path); rerr != nil {
			return fmt.Errorf("写入后校验失败：%v；自动还原失败（原内容保留在 %s）：%v", verr, stage, rerr)
		}
		restored = true
		return withTxResult(fmt.Errorf("写入后校验失败，已自动还原：%w", verr), true, false)
	}
	restored = true
	return nil
}

// stageCopy 把 path 复制到同目录下的隐藏临时文件（.name.mltx-xxxx）。
// 同目录是为了还原时能 rename 原子覆盖；隐藏名是为了默认扫描不把它当曲目。
// 留底文件沿用原文件的权限与属主，还原后不会把 644 的歌词变成 600。
func stageCopy(path string) (string, error) {
	in, err := os.Open(path) // #nosec G304 -- 调用方传入已校验音乐目录内的文件
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return "", err
	}
	base := stageBaseName(filepath.Base(path))
	tmp := filepath.Join(filepath.Dir(path), "."+base+".mltx-"+randHex(6))
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm()) // #nosec G304 -- tmp 由同目录 + 固定后缀拼出
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return "", err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return "", err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	PreserveOwner(tmp, path)
	return tmp, nil
}

const txStageMaxBaseBytes = 230 // "."+base+".mltx-"+12 位 hex 后仍不超过 255 字节

// stageBaseName 把原文件名裁到留底名预算内；正常短名保持原样。
func stageBaseName(base string) string {
	if len(base) <= txStageMaxBaseBytes {
		return base
	}
	ext := filepath.Ext(base)
	budget := txStageMaxBaseBytes - len(ext)
	if len(ext) == 0 || budget < 1 {
		return txTruncateUTF8(base, txStageMaxBaseBytes)
	}
	stem := strings.TrimSuffix(base, ext)
	stem = txTruncateUTF8(stem, budget)
	if stem == "" {
		return txTruncateUTF8(base, txStageMaxBaseBytes)
	}
	return stem + ext
}

func txTruncateUTF8(s string, max int) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n+len(string(r)) > max {
			break
		}
		b.WriteRune(r)
		n += len(string(r))
	}
	out := strings.TrimRight(b.String(), " .")
	if out == "" {
		return "f"
	}
	return out
}

// restoreFile 用留底文件原子覆盖回原路径。
func restoreFile(stage, path string) error {
	if err := atomicfs.RenameRetry(stage, path); err != nil {
		// 极端情况下 rename 失败（跨设备等），退回整份复制，保证能还原。
		return copyOver(stage, path)
	}
	syncDirQuiet(filepath.Dir(path))
	return nil
}

func copyOver(src, dst string) error {
	in, err := os.Open(src) // #nosec G304 -- src 为同目录留底文件
	if err != nil {
		return err
	}
	defer in.Close()
	mode := os.FileMode(0o644)
	if info, statErr := in.Stat(); statErr == nil {
		mode = info.Mode().Perm()
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_TRUNC|os.O_CREATE, mode) // #nosec G304 -- dst 为刚写入的原路径
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	syncDirQuiet(filepath.Dir(dst))
	return nil
}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		// 读不到随机源时退化成时间戳，避免所有并发写入撞同一个留底名。
		return fmt.Sprintf("%012x", int64(os.Getpid())*1e9+time.Now().UnixNano()%1e9)
	}
	return hex.EncodeToString(b)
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
	var key string
	if abs, ok := absCleanPath(dir); ok {
		key = abs
	} else {
		key = filepath.Clean(dir)
	}
	// Windows 路径大小写不敏感：同一目录的不同大小写写法必须落到同一个节流 key，
	// 与 SourceKey/LockPaths 的口径一致，否则会重复 ReadDir 并更快触发 key 上限。
	if runtime.GOOS == "windows" {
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
