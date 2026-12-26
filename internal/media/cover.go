package media

// 封面：读取后落地为自有缩略图（默认 240px 宽），避免首屏反复传输/解码 1000~3000px 原图。
// 界面最大展示 120px（CSS .cover img），240px 已覆盖 2x 高清屏；缩略图按源文件签名缓存。

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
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
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
	xdraw "golang.org/x/image/draw"
	// coverExts 声明支持 .webp，但标准库只有 jpeg/png/gif，webp 解码需在这里注册，
	// 否则 webp 封面的 DecodeConfig/Decode 都会失败，只能回退发送原图。
	_ "golang.org/x/image/webp"
	// BMP/TIFF 常见于老 FLAC 内嵌封面；注册解码器后可在扫描落盘前转成 JPEG，
	// 避免不识别的原始字节被读时校验删除后反复重扫。
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
)

const (
	CoverThumbWidth     = 240
	CoverMaxSourceBytes = 25 << 20
	// CoverEmbedMax 是内嵌封面的上限，与 provider 的下载响应上限保持一致。
	CoverEmbedMax = 12 << 20
	// 尺寸/算法调整时改这个版本号：旧缩略图自然失效，ThumbGC 按标记清理磁盘。
	// v3：缩放从「全尺寸 RGBA 中间层 + 盒式采样」改为 ApproxBiLinear 直缩，
	// 输出像素会有细微差异，因此必须换版本号让旧文件重新生成。
	CoverThumbVersion = "v3-240"
	// CoverMaxPixels 限制单张封面解码后的像素总量。4000 万像素按 RGBA 约 160MB，
	// 两路并发也是 320MB 级；而 20000×20000 的纯色 PNG 只有几百 KB，
	// 光看字节数完全挡不住这种「解压炸弹」。
	CoverMaxPixels = 40 * 1000 * 1000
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

func EmbeddedCoverMIME(data []byte) string {
	switch {
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		return "image/jpeg"
	case len(data) >= 4 && data[0] == 0x89 && data[1] == 'P' && data[2] == 'N' && data[3] == 'G':
		return "image/png"
	case len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a"):
		return "image/gif"
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp"
	default:
		return ""
	}
}

// coverPixelsOK 在 DecodeConfig 之后、整图 Decode 之前挡住解压炸弹。
// 用除法比较避免 Width*Height 在 int 上溢出。
func coverPixelsOK(cfg image.Config) bool {
	return cfg.Width > 0 && cfg.Height > 0 && cfg.Width <= CoverMaxPixels/cfg.Height
}

// coverBytesComplete 廉价校验图片尾部，不解码整图：
// 截断的 JPEG 没有 EOI（FF D9），截断的 PNG 没有 IEND 块；
// GIF 必须以 0x3B 结尾，WebP 的 RIFF 长度字段不能大于实际剩余字节。
// 允许 JPEG 末尾 16 字节内出现 EOI，兼容部分相机追加的填充字节。
func coverBytesComplete(data []byte, mime string) bool {
	switch mime {
	case "image/jpeg":
		start := len(data) - 2
		floor := len(data) - 16
		if floor < 0 {
			floor = 0
		}
		for i := start; i >= floor; i-- {
			if data[i] == 0xFF && data[i+1] == 0xD9 {
				return true
			}
		}
		return false
	case "image/png":
		return len(data) >= 16 && string(data[len(data)-8:len(data)-4]) == "IEND"
	case "image/gif":
		return len(data) > 0 && data[len(data)-1] == 0x3B
	case "image/webp":
		// RIFF: "RIFF" + uint32(LE) 数据长度 + "WEBP" + chunks。
		// 长度字段只覆盖 WEBP 四个字节及其后的 chunk，不含前 8 字节头。
		if len(data) < 12 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
			return false
		}
		declared := int64(binary.LittleEndian.Uint32(data[4:8]))
		available := int64(len(data) - 8)
		return declared >= 4 && declared <= available
	default:
		return false
	}
}

// NormalizeCoverForEmbedding 统一容器可移植的封面格式：JPEG/PNG 原样保留，
// 其它已注册格式（GIF/WebP 等）转为 JPEG，避免把不兼容字节错标成 JPEG。
func NormalizeCoverForEmbedding(cover []byte) ([]byte, string, error) {
	if len(cover) == 0 {
		return nil, "", nil
	}
	// 上限检查放在所有 MIME 分支之前：JPEG/PNG 现在“原样返回”，旧实现会绕
	// 过下面的转码分支检查，后续新增调用方一旦漏掉入口限流就会把超大图写进标签。
	if len(cover) > CoverEmbedMax {
		return nil, "", fmt.Errorf("封面超过内嵌上限 %d 字节", CoverEmbedMax)
	}
	mime := EmbeddedCoverMIME(cover)
	if mime == "" {
		return nil, "", fmt.Errorf("不支持的封面格式")
	}
	// 魔数只能证明文件头对，截断的 JPEG/PNG/GIF/WebP 也能过这一关；写进标签后
	// 播放器会读到半张图。这里先做尾部完整性校验，再进入尺寸/转码流程。
	if !coverBytesComplete(cover, mime) {
		return nil, "", fmt.Errorf("封面数据不完整（%s 尾部校验失败）", mime)
	}
	if mime == "image/jpeg" || mime == "image/png" {
		cfg, _, err := image.DecodeConfig(bytes.NewReader(cover))
		if err != nil {
			return nil, "", fmt.Errorf("封面头部解析失败：%w", err)
		}
		if !coverPixelsOK(cfg) {
			return nil, "", fmt.Errorf("封面尺寸 %dx%d 超过解码像素上限 %d", cfg.Width, cfg.Height, CoverMaxPixels)
		}
		return cover, mime, nil
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(cover))
	if err != nil {
		return nil, "", fmt.Errorf("封面头部解析失败：%w", err)
	}
	if !coverPixelsOK(cfg) {
		return nil, "", fmt.Errorf("封面尺寸 %dx%d 超过解码像素上限 %d", cfg.Width, cfg.Height, CoverMaxPixels)
	}
	// 整图解码与重编码都会按像素占用大块内存，统一走 coverDecodeSem；
	// 这里必须等待空位，不能“满了就跳过”，否则本次写入会失败或丢掉封面。
	coverDecodeSem <- struct{}{}
	defer func() { <-coverDecodeSem }()
	img, _, err := image.Decode(bytes.NewReader(cover))
	if err != nil {
		return nil, "", fmt.Errorf("封面解码失败：%w", err)
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 90}); err != nil {
		return nil, "", fmt.Errorf("封面转 JPEG 失败：%w", err)
	}
	if out.Len() > CoverEmbedMax {
		return nil, "", fmt.Errorf("转换后的封面超过内嵌上限 %d 字节", CoverEmbedMax)
	}
	return out.Bytes(), "image/jpeg", nil
}

// NormalizeEmbeddedCoverForCache 把扫描读到的内嵌封面规范成读时校验一定能通过
// 的缓存字节：JPEG/PNG/GIF/WebP 保留原始字节（只做尾部完整性校验），BMP/TIFF
// 等可解码格式转成 JPEG；无法识别或已损坏的数据返回 false，由扫描直接跳过，
// 不再先落盘再被 ServeCoverHash 删除形成 404 重扫循环。
func NormalizeEmbeddedCoverForCache(cover []byte) ([]byte, bool) {
	if len(cover) == 0 || len(cover) > CoverEmbedMax {
		return nil, false
	}
	if mime := EmbeddedCoverMIME(cover); mime != "" {
		if !coverBytesComplete(cover, mime) {
			return nil, false
		}
		return cover, true
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(cover))
	if err != nil || !coverPixelsOK(cfg) {
		return nil, false
	}
	// 扫描阶段最多 4 个 worker 同时处理封面；BMP/TIFF 等需要整图解码转 JPEG，
	// 复用同一解码闸门，避免多张大图同时展开造成瞬时内存峰值。
	coverDecodeSem <- struct{}{}
	defer func() { <-coverDecodeSem }()
	img, _, err := image.Decode(bytes.NewReader(cover))
	if err != nil {
		return nil, false
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 90}); err != nil {
		return nil, false
	}
	if out.Len() == 0 || out.Len() > CoverEmbedMax {
		return nil, false
	}
	return out.Bytes(), true
}

// CoverThumbPath 返回 src 的 240px 缩略图路径（按源路径/大小/mtime/版本缓存）。
func CoverThumbPath(src string) string {
	st, err := os.Stat(src)
	sig := src
	if err == nil {
		sig = fmt.Sprintf("%s|%d|%d|%s", src, st.Size(), st.ModTime().UnixNano(), CoverThumbVersion)
	}
	sum := sha256.Sum256([]byte(sig))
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

// ThumbGCBefore 只删 cutoff 之前生成的旧缩略图。启动时服务已经先开始监听，
// 如果这期间按新版本生成了同目录缩略图，不能把它们当成上一版一起删掉。
func ThumbGCBefore(cutoff time.Time) {
	dir := filepath.Join(store.DataDir(), "covers")
	marker := filepath.Join(dir, ".thumb-version")
	if b, err := os.ReadFile(marker); err == nil && strings.TrimSpace(string(b)) == CoverThumbVersion { // #nosec G304 -- marker 是应用私有缩略图缓存目录内的版本标记
		return
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, ent := range ents {
		name := ent.Name()
		if ent.IsDir() || !isCoverThumbFileName(name) {
			continue // 非缩略图文件名（如 embedded-xxx.jpg）一律不动
		}
		info, err := ent.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		_ = os.Remove(filepath.Join(dir, name))
	}
	_ = os.WriteFile(marker, []byte(CoverThumbVersion), 0o600)
}

// FinishCoverThumb 从源图生成 240px 宽的 JPEG 缩略图（专辑目录封面用），失败返回 false。
func FinishCoverThumb(src, dst string) bool {
	return finishCoverThumb(src, dst, CoverThumbWidth)
}

// finishCoverThumb 按指定宽度生成缩略图。源文件读取和缓存写入都在解码闸门
// 之外：慢盘/SMB 读挂起不会占住 coverDecodeSem 连带卡住标签写入和扫描；
// 信号量只包住按像素占用大内存的解码与重编码（4000x4000 的 RGBA 约 64MB）。
func finishCoverThumb(src, dst string, width int) bool {
	if width <= 0 || len(coverDecodeSem) >= cap(coverDecodeSem) {
		return false
	}
	data, ok := readCoverThumbSource(src)
	if !ok {
		return false
	}
	// 并发已满时本次回原图，缩略图会在后续请求里补生成，避免瞬间堆叠多张大图解码。
	thumb := makeCoverThumbJPEG(data, width)
	if len(thumb) == 0 {
		return false
	}
	// 走统一的原子写入：tmp+rename 且失败会清理 tmp，避免 obj/ 或 covers/
	// 根目录留下不计入统计的 .tmp 残骸。
	return WriteCoverFileAtomic(dst, thumb) == nil
}

// readCoverThumbSource 在进入解码闸门前把源图读入内存，只做 I/O 不占
// coverDecodeSem；读取和最终长度都受 CoverMaxSourceBytes 限制。
func readCoverThumbSource(src string) ([]byte, bool) {
	st, err := os.Stat(src)
	if err != nil || st.Size() <= 0 || st.Size() > CoverMaxSourceBytes {
		return nil, false
	}
	f, err := os.Open(src) // #nosec G304 -- src 为已入库专辑目录下的封面文件，仅只读读取
	if err != nil {
		return nil, false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, CoverMaxSourceBytes+1))
	if err != nil || len(data) == 0 || len(data) > CoverMaxSourceBytes {
		return nil, false
	}
	return data, true
}

// makeCoverThumbJPEG 在 coverDecodeSem 内完成解码、缩放与编码，返回前释放
// 槽位；并发已满时返回 nil，由调用方回退原图。
func makeCoverThumbJPEG(data []byte, width int) []byte {
	if width <= 0 || len(data) == 0 {
		return nil
	}
	select {
	case coverDecodeSem <- struct{}{}:
		defer func() { <-coverDecodeSem }()
	default:
		return nil
	}
	// 先读文件头尺寸：已经够小的图直接发原图，省掉整张解码和重编码。
	// 像素上限必须在「宽度够小」之前判断：极窄但超长的图宽度不超目标，
	// 却仍可能在解码时吃掉大量内存。
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return nil
	}
	if !coverPixelsOK(cfg) {
		return nil
	}
	if cfg.Width <= width {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	b := img.Bounds()
	// 畸形图片可能让 DecodeConfig 与 Decode 结果不一致，这里再挡一次除零。
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return nil
	}
	dstw := width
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
		return nil
	}
	if buf.Len() == 0 {
		return nil
	}
	return buf.Bytes()
}

// ThumbnailJPEGWidth 按指定宽度生成 JPEG：宽度超过目标才缩小，小图不放大但会重新
// 编码成 JPEG（PNG/GIF/WebP 也能直接进封面缓存）。
func ThumbnailJPEGWidth(data []byte, width int) []byte {
	if len(data) == 0 || len(data) > CoverMaxSourceBytes || width <= 0 {
		return nil
	}
	// 这里必须等空位而不是“满了就跳过”：扫描阶段一次会处理大量大封面，
	// 非阻塞跳过会让那几首曲目的 cover_embedded_path 永久留空，页面就不显示图。
	coverDecodeSem <- struct{}{}
	defer func() { <-coverDecodeSem }()
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return nil
	}
	if !coverPixelsOK(cfg) {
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
	// 宽度本来就不超过目标的图不需要放大，但仍要重新编码成 JPEG：
	// 旧逻辑遇到「尺寸小、字节数大」的 PNG 会直接 return nil，封面被丢掉。
	dstw := b.Dx()
	if dstw > width {
		dstw = width
	}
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

// ServeCover 返回封面：优先自有缩略图（磁盘缓存），失败回落到原图。
// 返回 true 表示已经写出可用响应（含 304）；返回 false 表示这张源图不可用
// （文件消失/读不出/生图失败且无可回退），调用方应继续走 hash、内嵌封面等兜底。
func ServeCover(w http.ResponseWriter, r *http.Request, src string) bool {
	dst := CoverThumbPath(src)
	if st, err := os.Stat(dst); err != nil || st.Size() == 0 {
		e := coverGenLock(dst)
		// 闭包 + defer 保证即使 FinishCoverThumb 里出现 panic（畸形图、越界等），
		// 锁也会被释放，否则同一封面的后续请求会永久卡住。
		// 生成在 coverStoreMu 之外完成：FinishCoverThumb 内部写入会拿读锁。
		func() {
			e.mu.Lock()
			defer coverGenUnlock(e)
			if st, err := os.Stat(dst); err == nil && st.Size() > 0 {
				return
			}
			_ = FinishCoverThumb(src, dst)
		}()
	}
	// 锁内把小封面读进内存即释放：慢客户端不占读锁阻塞 GC；不持有 fd 也避免
	// Windows 上 GC 并发删除时出现“文件被占用”的假性失败。
	coverStoreMu.RLock()
	data, modTime, ok := readCoverForServe(dst)
	coverStoreMu.RUnlock()
	if ok {
		// 只记内存命中时间（帮助 GC 不删热图），不写 mtime，避免唤醒 NAS 机械盘。
		touchCoverThumb(dst)
		w.Header().Set("Cache-Control", "private, max-age=86400")
		http.ServeContent(w, r, filepath.Base(dst), modTime, bytes.NewReader(data))
		return true
	}
	// 回退原图只缓存 1 分钟：否则并发满/生成失败时浏览器会把大图缓存一天，
	// 之后再也不会来请求缩略图。
	w.Header().Set("Cache-Control", "private, max-age=60")
	// 专辑目录原图不是 GC 的删除对象，直接 ServeFile 流式发送，避免每个并发
	// 请求都把最高 25MiB 的原图读进内存。只有缓存目录里的回退图需要在锁内
	// 读入内存，防止 Windows 慢客户端长期占用 fd 让 GC 删除失败。
	if rel, err := filepath.Rel(CoverRoot(), src); err == nil && rel != ".." &&
		!strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
		coverStoreMu.RLock()
		data, modTime, ok = readCoverForServe(src)
		coverStoreMu.RUnlock()
		if ok {
			http.ServeContent(w, r, filepath.Base(src), modTime, bytes.NewReader(data))
			return true
		}
		// 缓存目录里的回退图也读不出来（刚被 GC 删掉）：交给调用方走 hash/内嵌兜底，
		// 这里再 ServeFile 一次只会得到 404。
		return false
	}
	// 专辑目录原图用「先打开再发送」：Stat 之后、ServeFile 之前文件被删时，
	// ServeFile 会写出 404 却仍返回 true，调用方无法回退到 cover_hash。
	// 打开成功后 fd 仍然有效（POSIX 删除不影响已打开的句柄），能真正发送出内容。
	f, err := os.Open(src) // #nosec G304 -- src 来自扫描结果的封面路径
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() || st.Size() == 0 {
		return false
	}
	http.ServeContent(w, r, filepath.Base(src), st.ModTime(), f)
	return true
}
