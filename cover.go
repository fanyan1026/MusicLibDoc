package main

// 封面：读取后落地为自有缩略图（默认 240px 宽），避免首屏反复传输/解码 1000~3000px 原图。
// 界面最大展示 120px（CSS .cover img），240px 已覆盖 2x 高清屏；缩略图按源文件签名缓存。

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
	// coverExts 声明支持 .webp，但标准库只有 jpeg/png/gif，webp 解码需在这里注册，
	// 否则 webp 封面的 DecodeConfig/Decode 都会失败，只能回退发送原图。
	_ "golang.org/x/image/webp"
	// 缩放直接落到 240px 目标画布，避免按源图尺寸分配 RGBA 中间层。
	xdraw "golang.org/x/image/draw"
)

const (
	coverThumbWidth     = 240
	coverMaxSourceBytes = 25 << 20
	// 尺寸/算法调整时改这个版本号，旧缩略图自然失效，无需手工清理 data/covers。
	// v3：缩放从「全尺寸 RGBA 中间层 + 盒式采样」改为 ApproxBiLinear 直缩，
	// 输出像素会有细微差异，因此必须换版本号让旧文件重新生成。
	coverThumbVersion = "v3-240"
)

var (
	coverGenMu  sync.Mutex
	coverGenKey = map[string]*coverLockEntry{}
	// 大图解码峰值内存高（一张 3000px 图解码成 RGBA 约 36MB），限制同时解码数量。
	coverDecodeSem = make(chan struct{}, 2)
)

type coverLockEntry struct {
	mu   sync.Mutex
	refs int
}

func coverThumbPath(src string) string {
	st, err := os.Stat(src)
	sig := src
	if err == nil {
		sig = fmt.Sprintf("%s|%d|%d|%s", src, st.Size(), st.ModTime().UnixNano(), coverThumbVersion)
	}
	sum := md5.Sum([]byte(sig))
	return filepath.Join(store.DataDir(), "covers", hex.EncodeToString(sum[:])+".jpg")
}

func coverGenLock(key string) *coverLockEntry {
	coverGenMu.Lock()
	defer coverGenMu.Unlock()
	e := coverGenKey[key]
	if e == nil {
		e = &coverLockEntry{}
		coverGenKey[key] = e
		if len(coverGenKey) > 4096 {
			// 只回收没人持有的锁：旧实现直接重建 map，同一路径可能拿到两把锁，
			// 导致并发重复生成同一个缩略图文件。
			for k, v := range coverGenKey {
				if v.refs == 0 {
					delete(coverGenKey, k)
				}
			}
		}
	}
	e.refs++
	return e
}

func coverGenUnlock(e *coverLockEntry) {
	e.mu.Unlock()
	coverGenMu.Lock()
	e.refs--
	coverGenMu.Unlock()
}

// finishCoverThumb 从源图生成 240px 宽的 JPEG 缩略图，失败返回 false（调用方发原图）。
func finishCoverThumb(src, dst string) bool {
	if st, err := os.Stat(src); err != nil || st.Size() > coverMaxSourceBytes {
		return false
	}
	// 并发已满时本次回原图，缩略图会在后续请求里补生成，避免瞬间堆叠多张大图解码。
	select {
	case coverDecodeSem <- struct{}{}:
		defer func() { <-coverDecodeSem }()
	default:
		return false
	}

	f, err := os.Open(src)
	if err != nil {
		return false
	}
	defer f.Close()
	// 先读文件头尺寸：已经够小的图直接发原图，省掉整张解码和重编码。
	cfg, _, err := image.DecodeConfig(f)
	if err != nil || cfg.Width <= coverThumbWidth || cfg.Height <= 0 {
		return false
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return false
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return false
	}
	b := img.Bounds()
	// 畸形图片可能解出 0 宽/0 高，下面按 Dx() 做除法会 panic，
	// 而 panic 会让 serveCover 里持有的生成锁漏掉 Unlock。
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return false
	}
	dstw := coverThumbWidth
	dsth := b.Dy() * dstw / b.Dx()
	if dsth < 1 {
		dsth = 1
	}
	// 直接缩到 240px 画布，不再为源图单独分配全尺寸 RGBA 中间层。
	// 旧写法 image.NewRGBA(b) 对 4000×4000 封面色要 64MB，解码并发 2 时峰值近 300MB；
	// ApproxBiLinear 在缩小倍数大于 1 时同样按源像素足迹做加权平均，
	// 观感与原来的盒式采样基本一致，但只有目标画布这一块内存。
	thumb := image.NewRGBA(image.Rect(0, 0, dstw, dsth))
	xdraw.ApproxBiLinear.Scale(thumb, thumb.Rect, img, b, xdraw.Src, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, thumb, &jpeg.Options{Quality: 80}); err != nil {
		return false
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return false
	}
	tmp := dst + "." + strconv.FormatInt(time.Now().UnixNano(), 10) + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return false
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return false
	}
	return true
}

// serveCover 返回封面：优先自有缩略图（磁盘缓存），失败回落到原图。
func serveCover(w http.ResponseWriter, r *http.Request, src string) {
	coverThumbGC()
	dst := coverThumbPath(src)
	if st, err := os.Stat(dst); err == nil && st.Size() > 0 {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		http.ServeFile(w, r, dst)
		return
	}
	e := coverGenLock(dst)
	// 闭包 + defer 释放：finishCoverThumb 若因畸形图 panic，旧写法会漏掉
	// Unlock，该封面路径的后续请求会永久阻塞（goroutine 泄漏）。
	done := func() bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		if st, err := os.Stat(dst); err == nil && st.Size() > 0 {
			return true
		}
		return finishCoverThumb(src, dst)
	}()
	coverGenUnlock(e)
	if done {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		http.ServeFile(w, r, dst)
		return
	}
	// 回退发原图时不能给长缓存：并发槽满（coverDecodeSem）会走这里，
	// 若也设 86400，浏览器会把 1~3MB 原图缓存一天，缩略图后来生成也不会再请求。
	w.Header().Set("Cache-Control", "public, max-age=60")
	http.ServeFile(w, r, src)
}

var coverThumbGCOnce sync.Once

// coverThumbGC 缩略图版本号变化时清掉上一版遗留的文件。
// coverThumbPath 的签名含 coverThumbVersion，换版本后旧缩略图不会再被引用，
// 不清就会一直堆在 data/covers（上千张约 20MB/次升级）。
// 只删 32 位十六进制命名的缩略图；内嵌封面是 embedded-<32hex>.jpg，长度不同，不受影响。
func coverThumbGC() {
	coverThumbGCOnce.Do(func() {
		dir := filepath.Join(store.DataDir(), "covers")
		marker := filepath.Join(dir, ".thumb-version")
		if b, err := os.ReadFile(marker); err == nil && strings.TrimSpace(string(b)) == coverThumbVersion {
			return
		}
		if entries, err := os.ReadDir(dir); err == nil {
			for _, ent := range entries {
				if ent.IsDir() {
					continue
				}
				n := ent.Name()
				// 32 位 hex + ".jpg" = 36 字符；内嵌封面文件名更长，天然被排除。
				if len(n) != 36 || !strings.HasSuffix(n, ".jpg") || !isHex32(n[:32]) {
					continue
				}
				_ = os.Remove(filepath.Join(dir, n))
			}
		}
		// 目录可能还不存在。先建好再写标记，否则标记落不下去，
		// 下次启动会把这一次刚生成的缩略图全部白删一遍。
		if os.MkdirAll(dir, 0o755) == nil {
			_ = os.WriteFile(marker, []byte(coverThumbVersion), 0o644)
		}
	})
}

func isHex32(s string) bool {
	if len(s) != 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
