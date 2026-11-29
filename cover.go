package main

// 封面：与 1.8.38 一样输出 480px 宽的缩略图（老版用 PIL，这里用标准库解码 + 盒式采样缩放）。
// 原始封面往往 1000~3000px，1429 张专辑直接发原图会让首屏很慢。

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

const coverThumbWidth = 480
const coverMaxSourceBytes = 25 << 20

var (
	coverGenMu  sync.Mutex
	coverGenKey = map[string]*sync.Mutex{}
)

func coverThumbPath(src string) string {
	st, err := os.Stat(src)
	sig := src
	if err == nil {
		sig = fmt.Sprintf("%s|%d|%d", src, st.Size(), st.ModTime().UnixNano())
	}
	sum := md5.Sum([]byte(sig))
	return filepath.Join(store.DataDir(), "covers", hex.EncodeToString(sum[:])+".jpg")
}

func coverGenLock(key string) *sync.Mutex {
	coverGenMu.Lock()
	defer coverGenMu.Unlock()
	m := coverGenKey[key]
	if m == nil {
		m = &sync.Mutex{}
		coverGenKey[key] = m
		if len(coverGenKey) > 4096 {
			// 简单清理：超过上限就重建表，已存在的锁对象仍在用也能正常结束
			coverGenKey = map[string]*sync.Mutex{key: m}
		}
	}
	return m
}

// finishCoverThumb 生成 480px 缩略图，失败时返回 ok=false（调用方发原图）。
func finishCoverThumb(src, dst string) bool {
	if st, err := os.Stat(src); err != nil || st.Size() > coverMaxSourceBytes {
		return false
	}
	f, err := os.Open(src)
	if err != nil {
		return false
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return false
	}
	b := img.Bounds()
	if b.Dx() <= coverThumbWidth {
		return false // 已经够小，直接发原图
	}
	dstw := coverThumbWidth
	dsth := b.Dy() * dstw / b.Dx()
	if dsth < 1 {
		dsth = 1
	}
	thumb := image.NewRGBA(image.Rect(0, 0, dstw, dsth))
	// 盒式采样：每个目标像素取源图对应矩形内的平均值，缩小时比最近邻干净
	for dy := 0; dy < dsth; dy++ {
		y0 := b.Min.Y + dy*b.Dy()/dsth
		y1 := b.Min.Y + (dy+1)*b.Dy()/dsth
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for dx := 0; dx < dstw; dx++ {
			x0 := b.Min.X + dx*b.Dx()/dstw
			x1 := b.Min.X + (dx+1)*b.Dx()/dstw
			if x1 <= x0 {
				x1 = x0 + 1
			}
			var r, g, bl, a, n uint64
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					cr, cg, cb, ca := img.At(x, y).RGBA()
					r += uint64(cr >> 8)
					g += uint64(cg >> 8)
					bl += uint64(cb >> 8)
					a += uint64(ca >> 8)
					n++
				}
			}
			if n == 0 {
				continue
			}
			off := thumb.PixOffset(dx, dy)
			thumb.Pix[off+0] = uint8(r / n)
			thumb.Pix[off+1] = uint8(g / n)
			thumb.Pix[off+2] = uint8(bl / n)
			thumb.Pix[off+3] = uint8(a / n)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, thumb, &jpeg.Options{Quality: 82}); err != nil {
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

// serveCover 返回封面：优先 480px 缩略图（磁盘缓存），失败回落到原图。
func serveCover(w http.ResponseWriter, r *http.Request, src string) {
	dst := coverThumbPath(src)
	if st, err := os.Stat(dst); err == nil && st.Size() > 0 {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		http.ServeFile(w, r, dst)
		return
	}
	mu := coverGenLock(dst)
	mu.Lock()
	done := false
	if st, err := os.Stat(dst); err == nil && st.Size() > 0 {
		done = true
	} else {
		done = finishCoverThumb(src, dst)
	}
	mu.Unlock()
	if done {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		http.ServeFile(w, r, dst)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeFile(w, r, src)
}
