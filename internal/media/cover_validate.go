package media

// 封面缓存读时完整性校验：缓存写入无 fsync，掉电、磁盘异常或历史坏文件可能
// 留下 0 字节/截断图片；ServeCoverHash 以前只看 Size()>0，坏图会被当成正常
// 封面一直下发。这里在命中缓存后做一次廉价的头尾结构校验，失败删除并回退，
// 并用 5 分钟内存标记避免每个请求重复扫描。

import (
	"bytes"
	"os"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

const (
	coverValidateMaxBytes = 16 << 20
	coverValidateTTL      = 5 * time.Minute
	coverValidateMemoMax  = 4096
)

type coverValidateEntry struct {
	size    int64
	modNano int64
	valid   bool
	expires time.Time
}

var coverValidateMemo = struct {
	sync.Mutex
	entries map[string]coverValidateEntry
}{entries: map[string]coverValidateEntry{}}

func forgetCoverValidation(path string) {
	coverValidateMemo.Lock()
	delete(coverValidateMemo.entries, path)
	coverValidateMemo.Unlock()
}

// coverFileValid 返回缓存图片是否通过结构校验。同一路径、大小与 mtime 在
// 5 分钟内复用结果，避免同一张坏图反复扫描；超过大小上限的文件不校验直接放行。
func coverFileValid(path string, st os.FileInfo, data []byte) bool {
	if len(data) > coverValidateMaxBytes {
		return true
	}
	now := time.Now()
	size, modNano := st.Size(), st.ModTime().UnixNano()
	coverValidateMemo.Lock()
	if ent, ok := coverValidateMemo.entries[path]; ok &&
		ent.size == size && ent.modNano == modNano && now.Before(ent.expires) {
		coverValidateMemo.Unlock()
		return ent.valid
	}
	coverValidateMemo.Unlock()
	valid := coverImageBytesValid(data)
	coverValidateMemo.Lock()
	if len(coverValidateMemo.entries) >= coverValidateMemoMax {
		for k, ent := range coverValidateMemo.entries {
			if now.After(ent.expires) {
				delete(coverValidateMemo.entries, k)
			}
		}
		if len(coverValidateMemo.entries) >= coverValidateMemoMax {
			coverValidateMemo.entries = map[string]coverValidateEntry{}
		}
	}
	coverValidateMemo.entries[path] = coverValidateEntry{
		size: size, modNano: modNano, valid: valid, expires: now.Add(coverValidateTTL),
	}
	coverValidateMemo.Unlock()
	return valid
}

var (
	coverJPEGMagic = []byte{0xFF, 0xD8, 0xFF}
	coverPNGMagic  = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}
	coverPNGEnd    = []byte{0x00, 0x00, 0x00, 0x00, 'I', 'E', 'N', 'D', 0xAE, 0x42, 0x60, 0x82}
)

// coverImageBytesValid 只检查格式魔数与尾部结束标记，不整图解码；缓存文件
// 由本应用生成，正常总是规范 JPEG，覆盖 PNG 兼容历史缓存。
func coverImageBytesValid(data []byte) bool {
	if len(data) >= 4 && bytes.HasPrefix(data, coverJPEGMagic) {
		return len(data) >= 4 && data[len(data)-2] == 0xFF && data[len(data)-1] == 0xD9
	}
	if bytes.HasPrefix(data, coverPNGMagic) {
		return bytes.HasSuffix(data, coverPNGEnd)
	}
	return false
}

// deleteCorruptCoverFile 在写锁下删除损坏缓存并等待同路径删除结束，避免与
// GC/写入并发。调用方不能持有 coverStoreMu 读锁。
func deleteCorruptCoverFile(path string) {
	coverStoreMu.Lock()
	waitCoverFileDelete(path)
	err := removeCoverFile(path)
	coverStoreMu.Unlock()
	forgetCoverValidation(path)
	if err != nil && !os.IsNotExist(err) {
		store.Logf("WARN", "Failed to remove corrupt cover cache file: "+err.Error())
	}
}

// readValidCoverFile 读取并校验缓存封面；损坏文件会被删除并返回 false，
// 由调用方回退到原图/内嵌封面或触发重建。
func readValidCoverFile(path string) ([]byte, time.Time, bool) {
	coverStoreMu.RLock()
	waitCoverFileDelete(path)
	st, err := os.Stat(path)
	if err != nil || st.Size() == 0 {
		coverStoreMu.RUnlock()
		return nil, time.Time{}, false
	}
	data, err := os.ReadFile(path) // #nosec G304 -- path 为封面缓存目录内路径，上层已校验
	coverStoreMu.RUnlock()
	if err != nil || len(data) == 0 {
		return nil, time.Time{}, false
	}
	if !coverFileValid(path, st, data) {
		deleteCorruptCoverFile(path)
		return nil, time.Time{}, false
	}
	return data, st.ModTime(), true
}
