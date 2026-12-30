package coverlib

// 内嵌封面缓存路径选择：按目录与内容哈希复用已落盘文件，并返回真正需要
// 写入的字节。写盘仍由调用方在扫描提交或标签编辑阶段执行。

import (
	"os"
	"path/filepath"
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/media"
)

var coverExists sync.Map // map[string]struct{}

// ClearExistsCache 清空已落盘封面路径的内存缓存。GC 物理删除文件后必须调用，
// 否则下一次扫描或视图重建会把已删除的路径重新写回曲库。
func ClearExistsCache() {
	coverExists.Range(func(k, _ interface{}) bool {
		coverExists.Delete(k)
		return true
	})
}

// HasCachedCover 判断路径是否在已落盘封面缓存中。
func HasCachedCover(path string) bool {
	_, ok := coverExists.Load(path)
	return ok
}

// RememberCachedCover 记录已确认落盘的封面路径。
func RememberCachedCover(path string) { coverExists.Store(path, struct{}{}) }

// ForgetCachedCover 移除已落盘封面路径缓存。
func ForgetCachedCover(path string) { coverExists.Delete(path) }

// PickEmbeddedCover 算出内嵌封面的落地路径，并返回真正需要落盘的字节。
// 超过 1MiB 的封面只保留 1000px 预览，避免整张原图常驻内存导致大库爆内存。
func PickEmbeddedCover(audioPath string, data []byte) (string, []byte) {
	if len(data) == 0 || len(data) > media.CoverEmbedMax {
		return "", nil
	}
	norm, ok := media.NormalizeEmbeddedCoverForCache(data)
	if !ok {
		// 不识别的坏封面/不支持且无法转码的格式直接跳过：落盘后也会被
		// ServeCoverHash 的读时校验删除，导致下次扫描重复写入的 404 循环。
		return "", nil
	}
	data = norm
	p := EmbeddedCoverPathIn(filepath.Dir(audioPath), data)
	if HasCachedCover(p) {
		// 缓存命中后仍二次确认文件确实存在：进程内曾发生过 GC，
		// coverExists 还留着但物理文件已经被删；直接返回会让曲库指向 404。
		if st, err := os.Stat(p); err == nil && st.Size() > 0 {
			return p, nil
		}
		ForgetCachedCover(p)
	}
	if st, err := os.Stat(p); err == nil && st.Size() > 0 {
		RememberCachedCover(p)
		return p, nil
	}
	payload := data
	if len(data) > media.CoverStoreOrigMax {
		if prev := media.PreviewJPEG(data); len(prev) > 0 {
			payload = prev
		}
		// 缩略失败（头部与尾部完整但内部数据损坏）时仍原样落盘（已受
		// CoverEmbedMax 限制），读时结构校验能通过，缓存链路仍有原始字节可回退。
	}
	return p, append([]byte(nil), payload...)
}
