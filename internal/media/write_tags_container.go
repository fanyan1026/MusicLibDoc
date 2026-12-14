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
func UpdateFlacTags(path string, updates map[string]string, lyrics *string, clearLyricLike bool, cover []byte) error {
	f, err := os.Open(path) // #nosec G304 -- path 为已入库音频文件，写回前由调用方做音乐根目录校验
	if err != nil {
		return err
	}
	defer f.Close()
	head := make([]byte, 4)
	if _, err := io.ReadFull(f, head); err != nil || string(head) != "fLaC" {
		return errors.New("不是标准 FLAC 文件")
	}
	type block struct {
		typ  byte
		body []byte
	}
	var blocks []block
	pos := 4
	audioStart := 4
	for {
		h := make([]byte, 4)
		if _, err := io.ReadFull(f, h); err != nil {
			return errors.New("FLAC 元数据块损坏")
		}
		typ := h[0] & 0x7F
		length := int(h[1])<<16 | int(h[2])<<8 | int(h[3])
		body := make([]byte, length)
		if _, err := io.ReadFull(f, body); err != nil {
			return errors.New("FLAC 元数据块损坏")
		}
		blocks = append(blocks, block{typ, body})
		last := h[0]&0x80 != 0
		pos += 4 + length
		if last {
			audioStart = pos
			break
		}
	}
	if len(cover) > 0 {
		// 只替换正面(front=3)与其它(other=0)封面；封底、内页、艺人照等多图
		// 资产一旦被全删就不可恢复（修复回退路径会走到这里）。
		var kept []block
		for _, b := range blocks {
			if b.typ == 6 && isReplaceablePictureBlock(b.body) {
				continue
			}
			kept = append(kept, b)
		}
		if len(kept) == 0 {
			kept = blocks
		}
		blocks = kept
		pic := block{6, BuildPicture(cover)}
		blocks = append(blocks[:1], append([]block{pic}, blocks[1:]...)...)
	}
	updatesCopy := updates
	if updatesCopy == nil {
		updatesCopy = map[string]string{}
	}
	if lyrics != nil {
		updatesCopy["lyrics"] = *lyrics
		clearLyricLike = true
	}
	found := false
	for i := range blocks {
		if blocks[i].typ == 4 {
			blocks[i].body = rebuildVorbisBLock(blocks[i].body, updatesCopy, nil, clearLyricLike)
			found = true
		}
	}
	if !found {
		nb := block{4, rebuildVorbisBLock(nil, updatesCopy, nil, clearLyricLike)}
		blocks = append(blocks[:1], append([]block{nb}, blocks[1:]...)...)
	}
	var header []byte
	header = append(header, []byte("fLaC")...)
	for i, b := range blocks {
		if len(b.body) > 0xFFFFFF {
			return fmt.Errorf("FLAC 元数据块超过 24 位长度上限：%d 字节", len(b.body))
		}
		t := b.typ
		if i == len(blocks)-1 {
			t |= 0x80
		}
		length := len(b.body)
		header = append(header, t, byteFromInt(length>>16), byteFromInt(length>>8), byteFromInt(length))
		header = append(header, b.body...)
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
