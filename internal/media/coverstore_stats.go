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
