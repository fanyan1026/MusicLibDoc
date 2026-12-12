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
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// 会派生事务状态后缀的明细码。门禁会读这两个声明，断言每个
// base + suffix 组合都在 00-i18n.js 里有 @detail/<code> 英文模板。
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
	params := core.Obj{}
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
	// 不递归、不碰其它目录，避免启动时为了清残留把整个音乐库走一遍。
	sweepStaleTxInDir(filepath.Dir(path))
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
			_ = os.Remove(path)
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
			_ = os.Remove(path)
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
	tmp := filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".mltx-"+randHex(6))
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

// restoreFile 用留底文件原子覆盖回原路径。
func restoreFile(stage, path string) error {
	if err := os.Rename(stage, path); err != nil {
		// 极端情况下 rename 失败（跨设备等），退回整份复制，保证能还原。
		return copyOver(stage, path)
	}
	syncDirBestEffort(filepath.Dir(path))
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
	syncDirBestEffort(filepath.Dir(dst))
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

// TxSweepMaxAge 是留底文件的「超龄」门槛。正常写入事务窗口是秒级，
// 一小时还留在磁盘上的必然是进程中途被杀、来不及删的残留。
const TxSweepMaxAge = time.Hour

// txStageName 精确匹配留底文件名：.原文件名.mltx-<12 位小写十六进制>。
// 不能只判「以点开头且含 .mltx-」，否则像 .mltx-backup 这种同名前缀的
// 隐藏文件会被当成残骸删掉。
var txStageName = regexp.MustCompile(`^\..+\.mltx-[0-9a-f]{12}$`)

// IsTxStageName 判断文件名是否是 txwrite 的留底文件（.原名.mltx-<12 位十六进制>）。
// 扫描清理残留时复用同一判定，避免误删名字只是含 .mltx- 的普通隐藏文件。
func IsTxStageName(name string) bool {
	return txStageName.MatchString(name)
}

// sweepStaleTxInDir 只清理一个目录里的超龄留底文件，不递归。
func sweepStaleTxInDir(dir string) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-TxSweepMaxAge)
	for _, ent := range ents {
		if ent.IsDir() || !txStageName.MatchString(ent.Name()) {
			continue
		}
		info, err := ent.Info()
		if err != nil || !info.Mode().IsRegular() || !info.ModTime().Before(cutoff) {
			continue
		}
		_ = os.Remove(filepath.Join(dir, ent.Name()))
	}
}

// SweepStaleTxFiles 清理 dirs（含子目录）里超龄的 .name.mltx-xxxx 留底文件。
// 只删超龄的：正在写入的那些必须是新鲜的，否则会误删别人刚建的留底。
// skip 里的目录整棵跳过（与扫描排除目录一致，避免走进 .git 之类无意义的地方）。
// 返回删除的文件数和第一个错误；单个文件删不掉不影响其余。
func SweepStaleTxFiles(dirs []string, maxAge time.Duration, skip map[string]bool) (int, error) {
	if maxAge <= 0 {
		return 0, nil
	}
	cutoff := time.Now().Add(-maxAge)
	removed, firstErr := 0, error(nil)
	seen := map[string]bool{}
	for _, dir := range dirs {
		dir = filepath.Clean(dir)
		if dir == "" || dir == "." || seen[dir] {
			continue
		}
		seen[dir] = true
		walkRoot, werr := ResolveWalkRoot(dir)
		if werr != nil {
			if !os.IsNotExist(werr) && firstErr == nil {
				firstErr = werr
			}
			continue
		}
		_ = filepath.WalkDir(walkRoot, func(path string, d os.DirEntry, err error) error {
			skipPath := path
			if walkRoot != dir && strings.HasPrefix(path, walkRoot+string(os.PathSeparator)) {
				skipPath = dir + path[len(walkRoot):]
			}
			if err != nil {
				if firstErr == nil && !os.IsNotExist(err) {
					firstErr = err
				}
				// 单个目录读不动（权限/掉线）时跳过它，不要把整轮清理中断。
				if d != nil && d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			// 排除目录的配置项既可能是绝对路径，也可能只写目录名（如 ".git"、
			// "缓存"）。只按绝对路径查 skip 会让「按目录名排除」的目录被走进去，
			// 里面的超龄留底文件照样被删。两种写法都要认。
			if skip != nil && d.IsDir() && (skip[skipPath] || skip[d.Name()]) {
				return filepath.SkipDir
			}
			if d.IsDir() {
				return nil
			}
			name := d.Name()
			if !strings.HasPrefix(name, ".") || !txStageName.MatchString(name) {
				return nil
			}
			info, statErr := d.Info()
			if statErr != nil {
				return nil
			}
			if !info.Mode().IsRegular() || info.ModTime().After(cutoff) {
				return nil
			}
			// #nosec G122 -- 只删 WalkDir 自己报出来的、文件名严格匹配留底规则
			// 且已超龄的普通文件；路径来自用户配置的音乐目录，不是外部输入。
			if rmErr := os.Remove(path); rmErr != nil {
				if firstErr == nil {
					firstErr = rmErr
				}
				return nil
			}
			removed++
			return nil
		})
	}
	return removed, firstErr
}
