package playback

// M4A faststart：浏览器能解码普通 AAC，但 moov 在文件尾时读不到时长（进度条 0/0）。
// 这里只重排 box 顺序，不改音频数据。

import (
	"context"
	"io"
	"os"

	"github.com/fanyan1026/MusicLibDoc/internal/media"
)

// maxFaststartMoovBytes 与读取侧保持一致：moov 超过 64 MiB 时放弃缓存重排，
// 避免为了试听再次把超大元数据块整块读进内存。
const maxFaststartMoovBytes = 64 << 20

// StreamM4AFaststart 把文件尾的 moov 移到 mdat 之前，只把 moov 读入内存，
// 前缀与 mdat 正文用 Seek + io.CopyN 流式写入，避免额外复制整首音频。
func StreamM4AFaststart(src *os.File, dst io.Writer) (bool, error) {
	return StreamM4AFaststartContext(context.Background(), src, dst)
}

// StreamM4AFaststartContext 与 StreamM4AFaststart 相同，流式复制阶段响应 ctx 取消。
func StreamM4AFaststartContext(ctx context.Context, src *os.File, dst io.Writer) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	st, err := src.Stat()
	if err != nil {
		return false, err
	}
	tops := media.M4ATopLevelBoxes(src, st.Size())
	var moov, firstMdat *media.M4ABoxRef
	for i := range tops {
		if tops[i].Typ == "moov" && moov == nil {
			moov = &tops[i]
		}
		if tops[i].Typ == "mdat" && firstMdat == nil {
			firstMdat = &tops[i]
		}
	}
	if moov == nil || firstMdat == nil || moov.Start < firstMdat.Start {
		return false, nil
	}
	moovLen := moov.End - moov.Start
	if moovLen <= 0 || moovLen > maxFaststartMoovBytes {
		return false, nil
	}
	newMoov := make([]byte, moovLen)
	if _, err := src.ReadAt(newMoov, int64(moov.Start)); err != nil {
		return false, err
	}
	// 只有原来位于首个 mdat 与 moov 之间的数据会后移；moov 后面的
	// mdat 在重排前后绝对位置不变，不能统一增加所有 chunk offset。
	if err := media.PatchM4AChunkOffsetsInRange(newMoov, 0, len(newMoov), int64(moovLen), int64(firstMdat.Start), int64(moov.Start)); err != nil {
		return false, err
	}

	copyRange := func(start, end int) error {
		if start >= end {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := src.Seek(int64(start), io.SeekStart); err != nil {
			return err
		}
		_, err := io.CopyN(dst, ctxReader{ctx: ctx, r: src}, int64(end-start))
		return err
	}
	if err := copyRange(0, firstMdat.Start); err != nil {
		return false, err
	}
	if _, err := dst.Write(newMoov); err != nil {
		return false, err
	}
	if err := copyRange(firstMdat.Start, moov.Start); err != nil {
		return false, err
	}
	if err := copyRange(moov.End, int(st.Size())); err != nil {
		return false, err
	}
	return true, nil
}
