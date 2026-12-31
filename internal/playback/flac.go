package playback

// FLAC 封面兼容：部分文件的 PICTURE 块 MIME/图像头不规范，Chrome 解析元数据
// 会整首报 DEMUXER_ERROR_COULD_NOT_OPEN。这里只做检测与「去 PICTURE」无损拷贝，
// 不改变音频帧。

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
)

var picMagic = [][]byte{
	{0xFF, 0xD8, 0xFF}, []byte("\x89PNG\r\n\x1a\n"),
	[]byte("GIF87a"), []byte("GIF89a"), []byte("BM"),
}

type flacPicVerdict struct {
	bad   bool
	size  int64
	mtime int64
}

var (
	flacPicMu    sync.Mutex
	flacPicCache = map[string]flacPicVerdict{}
)

const flacPicCacheMax = 2048

// BadPicture 带按「路径 + 大小 + mtime」的缓存：播放器一次试听会发多个
// Range 请求，每请求都整块读 16MB PICTURE 在 SMB 上会让首帧明显变慢。
func BadPicture(path string) bool {
	st, err := os.Stat(path) // #nosec G703 -- path 为 API 层已校验音乐目录后的曲目/缓存路径
	if err != nil {
		return false
	}
	key := path
	flacPicMu.Lock()
	if v, ok := flacPicCache[key]; ok && v.size == st.Size() && v.mtime == st.ModTime().UnixNano() {
		flacPicMu.Unlock()
		return v.bad
	}
	flacPicMu.Unlock()
	bad := BadPictureUncached(path)
	flacPicMu.Lock()
	if len(flacPicCache) >= flacPicCacheMax {
		// 满了不能整表清空：试听会连着请求同一批曲目（切歌、拖进度条），清空后
		// 下一轮每首都得重新读一遍 FLAC 头。清一半就够，而且刚插入的条目留住，
		// 正在反复试听的曲目不会被连带丢掉。
		drop := 0
		for k := range flacPicCache {
			delete(flacPicCache, k)
			drop++
			if drop >= flacPicCacheMax/2 {
				break
			}
		}
	}
	flacPicCache[key] = flacPicVerdict{bad: bad, size: st.Size(), mtime: st.ModTime().UnixNano()}
	flacPicMu.Unlock()
	return bad
}

// BadPictureUncached 直接读 FLAC 头判断 PICTURE 是否异常；测试用。
func BadPictureUncached(path string) bool {
	st, err := os.Stat(path) // #nosec G703 -- path 为 API 层已校验音乐目录后的曲目/缓存路径
	if err != nil || st.Size() < 8 {
		return false
	}
	f, err := os.Open(path) // #nosec G304 G703 -- path 为已校验音乐目录后的曲目路径，仅只读探测
	if err != nil {
		return false
	}
	defer f.Close()
	head4 := make([]byte, 4)
	if _, err := io.ReadFull(f, head4); err != nil || string(head4) != "fLaC" {
		return false
	}
	last := false
	blocks := 0
	total := 0
	for !last {
		if _, err := io.ReadFull(f, head4); err != nil {
			return false
		}
		last = head4[0]&0x80 != 0
		btype := head4[0] & 0x7F
		size := int(head4[1])<<16 | int(head4[2])<<8 | int(head4[3])
		blocks++
		total += 4 + size
		if blocks > media.MaxFlacBlocks || total > media.MaxFlacMetaBytes {
			return true
		}
		if btype == 6 {
			body := make([]byte, size)
			if _, err := io.ReadFull(f, body); err != nil {
				return false
			}
			// 复用 tags.go 的 PICTURE 解析：它按 type(4)+mimeLen(4)+... 正确偏移，
			// 且对声明长度越界直接判无效，不能用截断数据冒充好封面。
			pic := media.ParsePicture(body)
			if pic == nil || len(pic.Data) == 0 {
				return true
			}
			if !strings.HasPrefix(strings.ToLower(pic.Mime), "image/") {
				return true
			}
			for _, m := range picMagic {
				if bytes.HasPrefix(pic.Data, m) {
					return false
				}
			}
			return true
		}
		if _, err := f.Seek(int64(size), io.SeekCurrent); err != nil {
			return false
		}
	}
	return false
}

// flacBlock 是保留的 FLAC 元数据块（PICTURE 不进入列表）。
type flacBlock struct {
	typ  byte
	body []byte
}

// StripPictures 去掉 PICTURE 块、音频帧原样拷贝（无损、纯 IO）。syncDir 可为 nil，
// 用于发布后 best-effort 同步父目录。
func StripPictures(src, dst string, syncDir func(string)) bool {
	return StripPicturesContext(context.Background(), src, dst, syncDir)
}

// StripPicturesContext 与 StripPictures 相同，拷贝音频帧阶段响应 ctx 取消；
// 取消时临时文件由 defer 清理，不发布半截缓存。
func StripPicturesContext(ctx context.Context, src, dst string, syncDir func(string)) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return false
	}
	f, err := os.Open(src) // #nosec G304 G703 -- src 为已校验音乐目录后的音频源文件，仅无损拷贝
	if err != nil {
		return false
	}
	defer f.Close()
	blocks, audioAt, ok := readFlacBlocks(f)
	if !ok || ctx.Err() != nil {
		return false
	}
	return writeFlacWithoutPictures(ctx, f, blocks, audioAt, dst, syncDir)
}

func readFlacBlocks(f *os.File) ([]flacBlock, int64, bool) {
	head4 := make([]byte, 4)
	if _, err := io.ReadFull(f, head4); err != nil || string(head4) != "fLaC" {
		return nil, 0, false
	}
	var blocks []flacBlock
	last := false
	total := 0
	for !last {
		if _, err := io.ReadFull(f, head4); err != nil {
			return nil, 0, false
		}
		last = head4[0]&0x80 != 0
		btype := head4[0] & 0x7F
		size := int(head4[1])<<16 | int(head4[2])<<8 | int(head4[3])
		total += 4 + size
		if len(blocks)+1 > media.MaxFlacBlocks || total > media.MaxFlacMetaBytes {
			return nil, 0, false
		}
		if btype == 6 {
			if _, err := f.Seek(int64(size), io.SeekCurrent); err != nil {
				return nil, 0, false
			}
			continue
		}
		body := make([]byte, size)
		if _, err := io.ReadFull(f, body); err != nil {
			return nil, 0, false
		}
		blocks = append(blocks, flacBlock{typ: btype, body: body})
	}
	audioAt, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, 0, false
	}
	return blocks, audioAt, true
}

func writeFlacWithoutPictures(ctx context.Context, src *os.File, blocks []flacBlock, audioAt int64, dst string, syncDir func(string)) bool {
	if ctx.Err() != nil {
		return false
	}
	o, err := os.CreateTemp(filepath.Dir(dst), filepath.Base(dst)+".*.tmp")
	if err != nil {
		return false
	}
	tmp := o.Name()
	defer func() { _ = os.Remove(tmp) }() // #nosec G703 -- dst/tmp 都在 data/playcache 下，文件名是曲目路径的哈希键，非请求可控
	if _, err := o.Write([]byte("fLaC")); err != nil {
		_ = o.Close()
		return false
	}
	for i, b := range blocks {
		flag := b.typ
		if i == len(blocks)-1 {
			flag |= 0x80
		}
		n := len(b.body)
		if n < 0 || n > 0xFFFFFF {
			_ = o.Close()
			return false
		}
		if _, err := o.Write([]byte{flag, media.ByteFromInt(n >> 16), media.ByteFromInt(n >> 8), media.ByteFromInt(n)}); err != nil {
			_ = o.Close()
			return false
		}
		if _, err := o.Write(b.body); err != nil {
			_ = o.Close()
			return false
		}
	}
	if _, err := src.Seek(audioAt, io.SeekStart); err != nil {
		_ = o.Close()
		return false
	}
	if _, err := io.Copy(o, ctxReader{ctx: ctx, r: src}); err != nil {
		_ = o.Close()
		return false
	}
	if ctx.Err() != nil {
		_ = o.Close()
		return false
	}
	if err := o.Sync(); err != nil {
		_ = o.Close()
		return false
	}
	if err := o.Close(); err != nil {
		return false
	}
	if ctx.Err() != nil {
		return false
	}
	if st, err := os.Stat(tmp); err == nil && st.Size() > 1024 { // #nosec G703 -- dst/tmp 都在 data/playcache 下，文件名是曲目路径的哈希键，非请求可控
		if err := atomicfs.RenameRetry(tmp, dst); err == nil { // #nosec G703 -- dst/tmp 都在 data/playcache 下，文件名是曲目路径的哈希键，非请求可控
			if syncDir != nil {
				syncDir(filepath.Dir(dst))
			}
			return true
		}
	}
	return false
}

// ctxReader 在每次 Read 前检查取消，让多 GB 的无损拷贝也能及时退出。
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
