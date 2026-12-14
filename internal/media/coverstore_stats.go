package media

// 封面库统计与读取错误告警：只读目录/文件元数据，供设置页与健康检查。

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// CoverStoreStats 统计缓存文件数与字节数。
// newFiles/newBytes = 内容寻址子目录 obj/（新实现）
// legacyFiles/legacyBytes = 根目录下旧版 embedded-*.jpg 与 32/64 位 hex 专辑缩略图
// （都是可重建的派生缓存，手动清理会删除，自动清理按 TTL 回收）。
// dirErr 非空表示「目录本身读不了」（权限/ACL），此时计数为 0 不代表缓存为空，
// 调用方应展示错误而不是「空缓存」。fileErrCount 是「单个文件 Info() 读不了」
// 的数量：目录本身可读、只是个别缓存文件异常，两者文案要分开，不能把单个
// 文件 ACL 异常误报成“整个目录不可读”。
func CoverStoreStats() (newFiles int, newBytes int64, legacyFiles int, legacyBytes int64, fileErrCount int, dirErr error) {
	if ents, e := os.ReadDir(CoverStoreDir()); e == nil {
		for _, ent := range ents {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".jpg") {
				continue
			}
			info, e2 := ent.Info()
			if e2 != nil {
				if !os.IsNotExist(e2) {
					noteCoverFileReadErr(filepath.Join(CoverStoreDir(), ent.Name()), e2)
					fileErrCount++
				}
				continue
			}
			newFiles++
			newBytes += info.Size()
		}
	} else {
		noteCoverRootReadErr("obj/", CoverStoreDir(), e)
		if !os.IsNotExist(e) {
			dirErr = e
		}
	}
	if ents, e := os.ReadDir(CoverRoot()); e == nil {
		for _, ent := range ents {
			name := ent.Name()
			if ent.IsDir() || !strings.HasSuffix(name, ".jpg") ||
				(!strings.HasPrefix(name, "embedded-") && !isCoverThumbFileName(name)) {
				continue
			}
			info, e2 := ent.Info()
			if e2 != nil {
				if !os.IsNotExist(e2) {
					noteCoverFileReadErr(filepath.Join(CoverRoot(), ent.Name()), e2)
					fileErrCount++
				}
				continue
			}
			legacyFiles++
			legacyBytes += info.Size()
		}
	} else {
		noteCoverRootReadErr("统计", CoverRoot(), e)
		if !os.IsNotExist(e) && dirErr == nil {
			dirErr = e
		}
	}
	return newFiles, newBytes, legacyFiles, legacyBytes, fileErrCount, dirErr
}

// noteCoverRootReadErr 把缓存目录不可读（权限/ACL，不含「还不存在」）记录出来，
// 否则设置页会把「读不了」显示成「0 个文件」，手动清理也像是什么都没做。
// 按小时限流，避免 /api/cache 刷新时刷屏。目录级与文件级各自独立限流：
// 共用同一个时间戳会让先出现的那类错误把另一类完全吞掉。
var (
	coverRootErrLogAt atomic.Int64
	coverFileErrLogAt atomic.Int64
)

func noteCoverRootReadErr(op, dir string, err error) {
	if err == nil || os.IsNotExist(err) {
		return
	}
	now := time.Now().Unix()
	prev := coverRootErrLogAt.Load()
	if now-prev < 3600 {
		return
	}
	if !coverRootErrLogAt.CompareAndSwap(prev, now) {
		return
	}
	store.Logf("WARN", fmt.Sprintf("Cover cache directory unreadable (%s %s): %v", op, dir, err))
}

// noteCoverFileReadErr 记录单个缓存文件读不了的具体路径，与目录级错误各自按小时限流，
// 让设置页的「详见服务端日志」确实能查到是哪个文件。
func noteCoverFileReadErr(path string, err error) {
	if err == nil || os.IsNotExist(err) {
		return
	}
	now := time.Now().Unix()
	prev := coverFileErrLogAt.Load()
	if now-prev < int64(coverErrLogInterval/time.Second) || !coverFileErrLogAt.CompareAndSwap(prev, now) {
		return
	}
	store.Logf("WARN", fmt.Sprintf("Cover cache file unreadable: %s: %v", path, err))
}

// sweepCoverTmpFiles 清掉进程被 kill/崩溃时留下的 .tmp 残骸。
// WriteCoverFileAtomic 的临时文件名是「<目标>.<纳秒>.tmp」，正常失败会自己删；
// 但崩溃后残留既不计入 CoverStoreStats（只统计 .jpg），也不会被 GC 枚举命中，
// 会一直占磁盘且不进入容量上限。只删超过 1 小时的，避免误删正在写的那份。
