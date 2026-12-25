package media

// 容器级标签写入：FLAC Vorbis 块重建与 MP3 ID3 更新。
import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

func rebuildVorbisBLock(body []byte, updates map[string]string, lyrics *string, clearLyricLike bool) []byte {
	comments := ParseVorbis(body)
	upLower := map[string]string{}
	for k, v := range updates {
		upLower[strings.ToLower(k)] = v
	}
	var keep []Comment
	for _, c := range comments {
		lk := strings.ToLower(c.Key)
		if _, ok := upLower[lk]; ok {
			continue
		}
		if clearLyricLike && IsLyricField(lk) {
			continue
		}
		keep = append(keep, c)
	}
	out := keep
	order := []string{"title", "artist", "album", "lyrics"}
	for _, k := range order {
		if v, ok := upLower[k]; ok {
			key := strings.ToUpper(k)
			out = append(out, Comment{Key: key, Value: v})
			delete(upLower, k)
		}
	}
	var rest []string
	for k := range upLower {
		rest = append(rest, k)
	}
	sort.Strings(rest)
	for _, k := range rest {
		key := k
		switch k {
		case "syncedlyrics", "unsyncedlyrics", "uslt":
			key = strings.ToUpper(k)
		}
		out = append(out, Comment{Key: key, Value: upLower[k]})
	}
	if lyrics != nil {
		out = append(out, Comment{Key: "LYRICS", Value: *lyrics})
	}
	return BuildVorbis(out)
}

// flacBlocks 是 FLAC 元数据块序列（不含 "fLaC" 标记）。
type flacBlocks []flacBlock

type flacBlock struct {
	typ  byte
	body []byte
}

func UpdateFlacTags(path string, updates map[string]string, lyrics *string, clearLyricLike bool, cover []byte) error {
	f, err := os.Open(path) // #nosec G304 -- path 为已入库音频文件，写回前由调用方做音乐根目录校验
	if err != nil {
		return err
	}
	defer f.Close()
	blocks, audioStart, err := readFlacBlocks(f)
	if err != nil {
		return err
	}
	if len(cover) > 0 {
		blocks = blocks.replaceCover(cover)
	}
	// updates 是调用方的 map，不能就地加 "lyrics"：调用方复用一个 map 处理多首
	// 曲目时，会把上一首的歌词带进下一首。需要加键时先真拷贝一份。
	updatesCopy := updates
	if lyrics != nil {
		updatesCopy = make(map[string]string, len(updates)+1)
		for k, v := range updates {
			updatesCopy[k] = v
		}
		updatesCopy["lyrics"] = *lyrics
		clearLyricLike = true
	} else if updatesCopy == nil {
		updatesCopy = map[string]string{}
	}
	blocks = blocks.withVorbis(updatesCopy, clearLyricLike)
	header, err := blocks.encode()
	if err != nil {
		return err
	}
	return writeAtomicStream(path, func(w io.Writer) error {
		if _, err := w.Write(header); err != nil {
			return err
		}
		if _, err := f.Seek(int64(audioStart), io.SeekStart); err != nil {
			return err
		}
		if _, err := io.Copy(w, f); err != nil {
			return err
		}
		// Windows 上打开着的文件不能 rename；复制完必须先关源文件。
		return f.Close()
	})
}

// FLAC 元数据块的总量与块数上限。块长度字段有 24 位，单个块就能声明 16MB；
// 损坏文件可以接成千上万个「零长度块」，每块都会分配一个结构：此前不做上限，
// 一个 500MB 的异常文件能把内存顶到 GB 级（NAS 直接 OOM）。正常 FLAC 的元数据
// 也就几十 KB（STREAMINFO + VORBIS_COMMENT + 几张封面），64MB/4096 块足够宽松。
const (
	maxFlacMetaBytes = 64 << 20
	maxFlacBlocks    = 4096
	// 供 playback 等跨包读取器复用同一套 FLAC 元数据上限。
	MaxFlacMetaBytes = maxFlacMetaBytes
	MaxFlacBlocks    = maxFlacBlocks
)

// readFlacBlocks 校验 "fLaC" 标记并逐块读出元数据，返回块序列与音频起始偏移。
func readFlacBlocks(f *os.File) (flacBlocks, int, error) {
	head := make([]byte, 4)
	if _, err := io.ReadFull(f, head); err != nil || string(head) != "fLaC" {
		return nil, 0, errors.New("不是标准 FLAC 文件")
	}
	var blocks flacBlocks
	pos, audioStart, total := 4, 4, 4
	for {
		h := make([]byte, 4)
		if _, err := io.ReadFull(f, h); err != nil {
			return nil, 0, errors.New("FLAC 元数据块损坏")
		}
		typ := h[0] & 0x7F
		length := int(h[1])<<16 | int(h[2])<<8 | int(h[3])
		total += 4 + length
		if total > maxFlacMetaBytes || len(blocks)+1 > maxFlacBlocks {
			return nil, 0, errors.New("FLAC 元数据块过多/过大，疑似文件损坏")
		}
		body := make([]byte, length)
		if _, err := io.ReadFull(f, body); err != nil {
			return nil, 0, errors.New("FLAC 元数据块损坏")
		}
		blocks = append(blocks, flacBlock{typ, body})
		last := h[0]&0x80 != 0
		pos += 4 + length
		if last {
			audioStart = pos
			break
		}
	}
	return blocks, audioStart, nil
}

// replaceCover 只替换正面(front=3)与其它(other=0)封面；封底、内页、艺人照等
// 多图资产一旦被全删就不可恢复（修复回退路径会走到这里）。
func (b flacBlocks) replaceCover(cover []byte) flacBlocks {
	var kept flacBlocks
	for _, blk := range b {
		if blk.typ == 6 && isReplaceablePictureBlock(blk.body) {
			continue
		}
		kept = append(kept, blk)
	}
	if len(kept) == 0 {
		// 原本只有可替换封面块时，kept 为空；不能把旧块找回来再插新图，
		// 否则会保留旧 front cover 并多出一张新 front cover（两份正面封面）。
		return flacBlocks{{6, BuildPicture(cover)}}
	}
	pic := flacBlock{6, BuildPicture(cover)}
	return append(kept[:1], append(flacBlocks{pic}, kept[1:]...)...)
}

// withVorbis 重建 VORBIS_COMMENT 块；没有就插在第一个块之后（保持 STREAMINFO 在首位）。
func (b flacBlocks) withVorbis(updates map[string]string, clearLyricLike bool) flacBlocks {
	found := false
	for i := range b {
		if b[i].typ == 4 {
			b[i].body = rebuildVorbisBLock(b[i].body, updates, nil, clearLyricLike)
			found = true
		}
	}
	if found {
		return b
	}
	nb := flacBlock{4, rebuildVorbisBLock(nil, updates, nil, clearLyricLike)}
	return append(b[:1], append(flacBlocks{nb}, b[1:]...)...)
}

// encode 拼回 "fLaC" + 逐块头与内容，并在最后一块打上 last 标记。
func (b flacBlocks) encode() ([]byte, error) {
	header := make([]byte, 0, len(b)*4)
	header = append(header, []byte("fLaC")...)
	for i, blk := range b {
		if len(blk.body) > 0xFFFFFF {
			return nil, fmt.Errorf("FLAC 元数据块超过 24 位长度上限：%d 字节", len(blk.body))
		}
		t := blk.typ
		if i == len(b)-1 {
			t |= 0x80
		}
		length := len(blk.body)
		header = append(header, t, byteFromInt(length>>16), byteFromInt(length>>8), byteFromInt(length))
		header = append(header, blk.body...)
	}
	return header, nil
}

// isReplaceablePictureBlock 判断 FLAC PICTURE 块是否属于「本次封面可以覆盖」的类型。
// PICTURE 块前 4 字节是 picture type（大端），3=front cover，0=other。
func isReplaceablePictureBlock(body []byte) bool {
	if len(body) < 4 {
		return true // 结构异常，按可替换处理
	}
	pt := int(binary.BigEndian.Uint32(body[:4]))
	return pt == 3 || pt == 0
}
func updateMp3Tags(path string, updates map[string]string, lyrics *string, clearLyricLike bool, cover []byte) error {
	texts := map[string]string{}
	for k, v := range updates {
		switch k {
		case "title", "artist", "album", "albumartist":
			texts[k] = v
		}
	}
	dropLyric := lyrics != nil || clearLyricLike
	return RewriteMP3(path, texts, lyrics, dropLyric, cover)
}
