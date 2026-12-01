package main

// 封面：读取后落地为自有缩略图（默认 240px 宽），避免首屏反复传输/解码 1000~3000px 原图。
// 界面最大展示 120px（CSS .cover img），240px 已覆盖 2x 高清屏；缩略图按源文件签名缓存。

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"image"
	stdDraw "image/draw"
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
	xdraw "golang.org/x/image/draw"
	// coverExts 声明支持 .webp，但标准库只有 jpeg/png/gif，webp 解码需在这里注册，
	// 否则 webp 封面的 DecodeConfig/Decode 都会失败，只能回退发送原图。
	_ "golang.org/x/image/webp"
)

const (
	coverThumbWidth     = 240
	coverMaxSourceBytes = 25 << 20
	// 尺寸/算法调整时改这个版本号：旧缩略图自然失效，coverThumbGC 按标记清理磁盘。
	// v3：缩放从「全尺寸 RGBA 中间层 + 盒式采样」改为 ApproxBiLinear 直缩，
	// 输出像素会有细微差异，因此必须换版本号让旧文件重新生成。
	coverThumbVersion = "v3-240"
)

var (
	coverGenMu  sync.Mutex
	coverGenKey = map[string]*coverLockEntry{}
	// 大图解码峰值内存高（一张 4000px 图解码成 RGBA 约 64MB），限制同时解码数量。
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

// coverThumbGC 在版本标记变化时清理旧缩略图：只删 32 位 hex 命名的 .jpg（缩略图），
// embedded-*.jpg 等内嵌封面落地文件不受影响。只在启动时（main 里 initPaths 之后）
// 调用一次；版本标记一致时只是一次小文件读取，后续不会重复删。
func coverThumbGC() {
	dir := filepath.Join(store.DataDir(), "covers")
	marker := filepath.Join(dir, ".thumb-version")
	if b, err := os.ReadFile(marker); err == nil && strings.TrimSpace(string(b)) == coverThumbVersion {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, ent := range ents {
		name := ent.Name()
		if ent.IsDir() || len(name) != 36 || !strings.HasSuffix(name, ".jpg") {
			continue
		}
		stem := name[:32]
		if _, err := hex.DecodeString(stem); err != nil {
			continue // 非 hex 文件名（如 embedded-xxx.jpg）一律不动
		}
		_ = os.Remove(filepath.Join(dir, name))
	}
	_ = os.WriteFile(marker, []byte(coverThumbVersion), 0o644)
}

// finishCoverThumb 从源图生成 240px 宽的 JPEG 缩略图，失败返回 false（调用方发原图）。
// 直接把解码结果缩到 240px 画布，不再按源图全尺寸分配 image.RGBA——
// 4000x4000 的 RGBA 约 64MB，sem=2 时是主要的内存峰值来源。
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
	// 畸形图片可能让 DecodeConfig 与 Decode 结果不一致，这里再挡一次除零。
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return false
	}
	dstw := coverThumbWidth
	dsth := b.Dy() * dstw / b.Dx()
	if dsth < 1 {
		dsth = 1
	}
	// ApproxBiLinear 降采样只取 4 邻域，时间复杂度不随源图像素增长；
	// 之前手写盒式平均虽更精细，但要先把整张图 draw 成 RGBA（64MB+），
	// 240px 最终显示 120px 的场景下这点质量差异看不出来。
	thumb := image.NewRGBA(image.Rect(0, 0, dstw, dsth))
	xdraw.ApproxBiLinear.Scale(thumb, thumb.Bounds(), img, b, stdDraw.Src, nil)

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

// thumbnailJPEG 把内嵌封面缩到 240px 宽，返回可直接落盘的小 JPEG。
// 扫描阶段遇到大于 200KB 的内嵌封面时不再把整张原图塞进 embeddedCoverWork：
// 上千首曲目的内嵌图会把内存撑爆，而界面本来就只用缩略图。
func thumbnailJPEG(data []byte) []byte {
	if len(data) == 0 || len(data) > coverMaxSourceBytes {
		return nil
	}
	select {
	case coverDecodeSem <- struct{}{}:
		defer func() { <-coverDecodeSem }()
	default:
		// 并发已满时本次跳过，下次扫描会再试。
		return nil
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= coverThumbWidth || cfg.Height <= 0 {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return nil
	}
	dstw := coverThumbWidth
	dsth := b.Dy() * dstw / b.Dx()
	if dsth < 1 {
		dsth = 1
	}
	thumb := image.NewRGBA(image.Rect(0, 0, dstw, dsth))
	xdraw.ApproxBiLinear.Scale(thumb, thumb.Bounds(), img, b, stdDraw.Src, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, thumb, &jpeg.Options{Quality: 80}); err != nil {
		return nil
	}
	return buf.Bytes()
}

// serveCover 返回封面：优先自有缩略图（磁盘缓存），失败回落到原图。
func serveCover(w http.ResponseWriter, r *http.Request, src string) {
	dst := coverThumbPath(src)
	if st, err := os.Stat(dst); err == nil && st.Size() > 0 {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		http.ServeFile(w, r, dst)
		return
	}
	e := coverGenLock(dst)
	// 闭包 + defer 保证即使 finishCoverThumb 里出现 panic（畸形图、越界等），
	// 锁也会被释放，否则同一封面的后续请求会永久卡住。
	done := func() bool {
		e.mu.Lock()
		defer coverGenUnlock(e)
		if st, err := os.Stat(dst); err == nil && st.Size() > 0 {
			return true
		}
		return finishCoverThumb(src, dst)
	}()
	if done {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		http.ServeFile(w, r, dst)
		return
	}
	// 回退原图只缓存 1 分钟：否则并发满/生成失败时浏览器会把大图缓存一天，
	// 之后再也不会来请求缩略图。
	w.Header().Set("Cache-Control", "public, max-age=60")
	http.ServeFile(w, r, src)
}
