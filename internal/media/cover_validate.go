package media

// 封面缓存读时完整性校验：缓存写入无 fsync，掉电、磁盘异常或历史坏文件可能
// 留下 0 字节/截断图片；ServeCoverHash 以前只看 Size()>0，坏图会被当成正常
// 封面一直下发。这里在命中缓存后做一次廉价的头尾结构校验，失败删除并回退，
// 并用 5 分钟内存标记避免每个请求重复扫描。

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"io"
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

// validateCoverData 统一校验图片字节：空数据、长度上限、格式魔数、尾部完整性、
// 头部尺寸解析与解码像素上限。上传/写入、扫描缓存与读时校验共用同一口径。
// 返回的 error 同时作为用户可见原因（写入路径依赖其中的中文文案）。
func validateCoverData(data []byte, maxBytes int) (string, image.Config, error) {
	if len(data) == 0 {
		return "", image.Config{}, fmt.Errorf("封面数据为空")
	}
	if maxBytes > 0 && len(data) > maxBytes {
		return "", image.Config{}, fmt.Errorf("封面超过大小上限 %d 字节", maxBytes)
	}
	mime := EmbeddedCoverMIME(data)
	if mime == "" {
		return "", image.Config{}, fmt.Errorf("不支持的封面格式")
	}
	if !coverBytesComplete(data, mime) {
		return "", image.Config{}, fmt.Errorf("封面数据不完整（%s 尾部校验失败）", mime)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return mime, image.Config{}, fmt.Errorf("封面头部解析失败：%w", err)
	}
	if !coverPixelsOK(cfg) {
		return mime, cfg, fmt.Errorf("封面尺寸 %dx%d 超过解码像素上限 %d", cfg.Width, cfg.Height, CoverMaxPixels)
	}
	return mime, cfg, nil
}

// coverFileValid 返回缓存图片是否通过统一结构校验。同一路径、大小与 mtime 在
// 5 分钟内复用结果，避免同一张坏图反复扫描；超过大小上限的文件直接判无效，
// 不能“不校验直接放行”。
func coverFileValid(path string, st os.FileInfo, data []byte) bool {
	if len(data) == 0 || len(data) > coverValidateMaxBytes {
		return false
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

// coverImageBytesValid 复用统一封面的校验口径（魔数、尾部完整性、DecodeConfig
// 与解码像素上限），但不整图解码；上传/内嵌与缓存读时判定必须保持一致，
// 否则合法 GIF/WebP 会被误删，或超大像素图会被放行。
func coverImageBytesValid(data []byte) bool {
	_, _, err := validateCoverData(data, coverValidateMaxBytes)
	return err == nil
}

// deleteCorruptCoverFile 在写锁下删除损坏缓存并等待同路径删除结束，避免与
// GC/写入并发。调用方不能持有 coverStoreMu 读锁；expected 用于复核文件在
// 释放读锁到重新拿到写锁之间未被并发重建替换，避免误删刚写好的新文件。
func deleteCorruptCoverFile(path string, expected os.FileInfo) {
	coverStoreMu.Lock()
	waitCoverFileDelete(path)
	if expected != nil {
		cur, err := os.Stat(path)
		if err != nil || cur.IsDir() != expected.IsDir() ||
			cur.Size() != expected.Size() || cur.ModTime().UnixNano() != expected.ModTime().UnixNano() {
			coverStoreMu.Unlock()
			forgetCoverValidation(path)
			return
		}
	}
	err := removeCoverFile(path)
	coverStoreMu.Unlock()
	forgetCoverValidation(path)
	if err != nil && !os.IsNotExist(err) {
		store.Logf("WARN", "Failed to remove corrupt cover cache file: "+err.Error())
	}
}

// readValidCoverFile 读取并校验缓存封面；损坏文件会被删除并返回 false，
// 由调用方回退到原图/内嵌封面或触发重建。超过大小上限的缓存文件在读取前
// 就判坏并删除，避免把异常大文件读进内存。
func readValidCoverFile(path string) ([]byte, time.Time, bool) {
	coverStoreMu.RLock()
	waitCoverFileDelete(path)
	st, err := os.Stat(path)
	if err != nil {
		coverStoreMu.RUnlock()
		return nil, time.Time{}, false
	}
	if st.IsDir() || st.Size() <= 0 || st.Size() > coverValidateMaxBytes {
		coverStoreMu.RUnlock()
		deleteCorruptCoverFile(path, st)
		return nil, time.Time{}, false
	}
	data, err := os.ReadFile(path) // #nosec G304 -- path 为封面缓存目录内路径，上层已校验
	coverStoreMu.RUnlock()
	if err != nil || len(data) == 0 {
		return nil, time.Time{}, false
	}
	if int64(len(data)) > coverValidateMaxBytes {
		deleteCorruptCoverFile(path, st)
		return nil, time.Time{}, false
	}
	if !coverFileValid(path, st, data) {
		deleteCorruptCoverFile(path, st)
		return nil, time.Time{}, false
	}
	return data, st.ModTime(), true
}

// validateCoverFileForServe 对专辑目录原图做流式读前校验：只读文件头/尾和
// DecodeConfig，不整图解码，限制大小与像素上限，避免每次请求把大图读进内存。
func validateCoverFileForServe(f *os.File, st os.FileInfo) bool {
	if st == nil || st.IsDir() {
		return false
	}
	size := st.Size()
	if size <= 0 || size > CoverMaxSourceBytes {
		return false
	}
	head := make([]byte, 16)
	n, err := f.ReadAt(head, 0)
	if n == 0 || (err != nil && err != io.EOF) {
		return false
	}
	head = head[:n]
	mime := EmbeddedCoverMIME(head)
	if mime == "" || !coverFileTailComplete(f, size, mime, head) {
		return false
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return false
	}
	cfg, _, err := image.DecodeConfig(f)
	if err != nil || !coverPixelsOK(cfg) {
		return false
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return false
	}
	return true
}

// coverFileTailComplete 在只读尾部 16 字节的前提下复刻 coverBytesComplete 的
// 结束标记判定，供流式发送专辑原图时使用。
func coverFileTailComplete(f *os.File, size int64, mime string, head []byte) bool {
	tailLen := int64(16)
	if size < tailLen {
		tailLen = size
	}
	tail := make([]byte, tailLen)
	n, err := f.ReadAt(tail, size-tailLen)
	if n != len(tail) || (err != nil && err != io.EOF) {
		return false
	}
	tail = tail[:n]
	switch mime {
	case "image/jpeg":
		for i := len(tail) - 2; i >= 0; i-- {
			if tail[i] == 0xFF && tail[i+1] == 0xD9 {
				return true
			}
		}
		return false
	case "image/png":
		return size >= 16 && len(tail) >= 8 && string(tail[len(tail)-8:len(tail)-4]) == "IEND"
	case "image/gif":
		return len(tail) > 0 && tail[len(tail)-1] == 0x3B
	case "image/webp":
		if size < 12 || len(head) < 12 || string(head[:4]) != "RIFF" || string(head[8:12]) != "WEBP" {
			return false
		}
		declared := int64(binary.LittleEndian.Uint32(head[4:8]))
		return declared >= 4 && declared <= size-8
	default:
		return false
	}
}
