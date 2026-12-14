package media

// ID3 重写：帧构造、整标签重写、APIC 可替换判定与分段。
import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf16"
)

func EncodeID3Text(ver byte, text string) (byte, []byte) {
	if ver == 4 {
		return 3, []byte(text)
	}
	units := utf16.Encode([]rune(text))
	raw := []byte{0xFF, 0xFE} // v2.3 使用带 BOM 的 UTF-16LE。
	for _, u := range units {
		raw = append(raw, byteFromUint16(u), byteFromUint16(u>>8))
	}
	return 1, raw
}

func TextFrame(id, text string) []byte {
	return TextFrameVersion(3, id, text)
}

func TextFrameVersion(ver byte, id, text string) []byte {
	enc, raw := EncodeID3Text(ver, text)
	payload := append([]byte{enc}, raw...)
	return MakeID3Frame(ver, id, payload)
}

func TXXXFrame(key, value string) []byte {
	return txxxFrameVersion(3, key, value)
}

func txxxFrameVersion(ver byte, key, value string) []byte {
	enc, encodedKey := EncodeID3Text(ver, key)
	_, encodedValue := EncodeID3Text(ver, value)
	payload := append([]byte{enc}, encodedKey...)
	if ver == 3 {
		payload = append(payload, 0, 0)
	} else {
		payload = append(payload, 0)
	}
	payload = append(payload, encodedValue...)
	return MakeID3Frame(ver, "TXXX", payload)
}

func usltFrameVersion(ver byte, text string) []byte {
	enc, descriptor := EncodeID3Text(ver, "MusicLibDoc")
	_, encodedText := EncodeID3Text(ver, text)
	payload := []byte{enc}
	payload = append(payload, []byte("eng")...)
	payload = append(payload, descriptor...)
	if ver == 3 {
		payload = append(payload, 0, 0)
	} else {
		payload = append(payload, 0)
	}
	payload = append(payload, encodedText...)
	return MakeID3Frame(ver, "USLT", payload)
}

// ID3TagForRewrite 校验当前重写器能够无损处理的 ID3 结构。
// 不支持的扩展头、反同步和帧标志必须在碰源文件前拒绝，避免解析失败后静默丢帧。
func ID3TagForRewrite(data []byte) (audioStart, bodyEnd int, ver byte, err error) {
	if len(data) < 3 || string(data[:3]) != "ID3" {
		return 0, 0, 0, nil
	}
	if len(data) < 10 {
		return 0, 0, 0, errors.New("ID3 标签头截断，已拒绝写入")
	}
	ver = data[3]
	if ver == 2 {
		// v2.2 支持读取，但写回统一升级为 v2.3：先完整校验帧，未知帧
		// 直接拒绝，避免升级过程中静默丢字段。
		if data[5] != 0 {
			return 0, 0, 0, errors.New("ID3v2.2 的压缩/反同步标签暂不支持无损升级")
		}
		for _, b := range data[6:10] {
			if b&0x80 != 0 {
				return 0, 0, 0, errors.New("ID3 标签长度不是合法的 Syncsafe 整数")
			}
		}
		size := Syncsafe(data[6:10])
		bodyEnd = 10 + size
		audioStart = bodyEnd
		if bodyEnd < 10 || audioStart > len(data) {
			return 0, 0, 0, errors.New("ID3 标签声明长度超过文件实际大小，已拒绝写入")
		}
		if _, err := SplitFramesV22(data[10:bodyEnd]); err != nil {
			return 0, 0, 0, err
		}
		return audioStart, bodyEnd, ver, nil
	}
	if ver != 3 && ver != 4 {
		return 0, 0, 0, fmt.Errorf("暂不支持重写 ID3v2.%d 标签", ver)
	}
	flags := data[5]
	if (ver == 3 && flags != 0) || (ver == 4 && flags&^0x10 != 0) {
		return 0, 0, 0, errors.New("ID3 扩展头、反同步或其它标签标志暂不支持无损重写")
	}
	for _, b := range data[6:10] {
		if b&0x80 != 0 {
			return 0, 0, 0, errors.New("ID3 标签长度不是合法的 Syncsafe 整数")
		}
	}
	size := Syncsafe(data[6:10])
	bodyEnd = 10 + size
	audioStart = bodyEnd
	if flags&0x10 != 0 {
		audioStart += 10
	}
	if bodyEnd < 10 || audioStart < bodyEnd || audioStart > len(data) {
		return 0, 0, 0, errors.New("ID3 标签声明长度超过文件实际大小，已拒绝写入")
	}
	if flags&0x10 != 0 && string(data[audioStart-10:audioStart-7]) != "3DI" {
		return 0, 0, 0, errors.New("ID3 footer 截断或损坏，已拒绝写入")
	}
	for pos := 10; pos < bodyEnd; {
		if bodyEnd-pos < 10 {
			for _, b := range data[pos:bodyEnd] {
				if b != 0 {
					return 0, 0, 0, errors.New("ID3 帧头截断，已拒绝写入")
				}
			}
			break
		}
		id := string(data[pos : pos+4])
		if strings.Trim(id, "\x00") == "" {
			for _, b := range data[pos:bodyEnd] {
				if b != 0 {
					return 0, 0, 0, errors.New("ID3 padding 中存在无法保留的数据")
				}
			}
			break
		}
		if data[pos+8] != 0 || data[pos+9] != 0 {
			return 0, 0, 0, fmt.Errorf("ID3 帧 %q 使用了暂不支持无损重写的压缩、反同步或其它标志", id)
		}
		var frameSize int
		if ver == 4 {
			for _, b := range data[pos+4 : pos+8] {
				if b&0x80 != 0 {
					return 0, 0, 0, fmt.Errorf("ID3 帧 %q 长度不是合法的 Syncsafe 整数", id)
				}
			}
			frameSize = Syncsafe(data[pos+4 : pos+8])
		} else {
			frameSize = int(binary.BigEndian.Uint32(data[pos+4 : pos+8]))
		}
		next := pos + 10 + frameSize
		if frameSize < 0 || next < pos || next > bodyEnd {
			return 0, 0, 0, fmt.Errorf("ID3 帧 %q 声明长度越界，已拒绝写入", id)
		}
		pos = next
	}
	return audioStart, bodyEnd, ver, nil
}

// RewriteMP3 用给定的文本帧/USLT 重建同版本 ID3 标签，音频数据原样保留。
// 无源标签时默认 ID3v2.3；v2.3 文本使用 UTF-16LE，v2.4 使用 UTF-8。
func RewriteMP3(path string, texts map[string]string, uslt *string, dropLyric bool, cover []byte) error {
	if len(cover) > 0 {
		normalized, _, err := NormalizeCoverForEmbedding(cover)
		if err != nil {
			return err
		}
		cover = normalized
	}
	src, err := os.Open(path) // #nosec G304 -- path 为已入库音频文件，写回前由调用方做音乐根目录校验
	if err != nil {
		return err
	}
	defer src.Close()
	head := make([]byte, 10)
	n, _ := io.ReadFull(src, head)
	if n >= 3 && string(head[:3]) == "ID3" && n < 10 {
		return errors.New("ID3 标签头截断，已拒绝写入")
	}
	tagData := head
	audioStart := 0
	if string(head[:3]) == "ID3" {
		size := Syncsafe(head[6:10])
		extra := size
		if head[5]&0x10 != 0 {
			extra += 10
		}
		rest := make([]byte, extra)
		if _, err := io.ReadFull(src, rest); err != nil {
			return errors.New("ID3 标签读取失败，已拒绝写入")
		}
		tagData = append(head, rest...)
		audioStart = len(tagData)
	}
	var frames []id3Frame
	end, bodyEnd, ver, err := ID3TagForRewrite(tagData)
	if err != nil {
		return err
	}
	if end > 0 {
		if ver == 2 {
			var splitErr error
			frames, splitErr = SplitFramesV22(tagData[10:bodyEnd])
			if splitErr != nil {
				return splitErr
			}
			ver = 3 // v2.2 写回统一升级为 v2.3
		} else {
			frames = SplitFrames(tagData[10:bodyEnd], ver)
		}
	} else {
		ver = 3
	}
	var kept []id3Frame
	for _, fr := range frames {
		if dropLyric && (fr.ID == "USLT" || fr.ID == "SYLT") {
			continue
		}
		if dropLyric && fr.ID == "TXXX" {
			if k, _, ok := DecodeTXXX(fr.Body); ok && IsLyricField(k) {
				continue
			}
		}
		// albumartist 统一走 TPE2：旧版本写过的 TXXX:albumartist 在这里丢掉，
		// 否则同一字段两种表示并存，读取可能拿到旧 TXXX 值。
		if fr.ID == "TXXX" && texts["albumartist"] != "" {
			if k, _, ok := DecodeTXXX(fr.Body); ok && strings.EqualFold(strings.TrimSpace(k), "albumartist") {
				continue
			}
		}
		// 只替换本次真正要改的帧。只嵌封面/只写歌词时 texts 为空，
		// 原有标题、歌手、专辑必须原样保留，不能静默清空元数据。
		switch fr.ID {
		case "TIT2":
			if _, ok := texts["title"]; ok {
				continue
			}
		case "TPE1":
			if _, ok := texts["artist"]; ok {
				continue
			}
		case "TALB":
			if _, ok := texts["album"]; ok {
				continue
			}
		case "TPE2":
			if _, ok := texts["albumartist"]; ok {
				continue
			}
		}
		if len(cover) > 0 && fr.ID == "APIC" && apicReplaceable(fr.Body) {
			continue
		}
		kept = append(kept, fr)
	}
	var body []byte
	for _, fr := range kept {
		body = append(body, MakeID3Frame(ver, fr.ID[:4], fr.Body)...)
	}
	if v, ok := texts["title"]; ok && v != "" {
		body = append(body, TextFrameVersion(ver, "TIT2", v)...)
	}
	if v, ok := texts["artist"]; ok && v != "" {
		body = append(body, TextFrameVersion(ver, "TPE1", v)...)
	}
	if v, ok := texts["album"]; ok && v != "" {
		body = append(body, TextFrameVersion(ver, "TALB", v)...)
	}
	if v, ok := texts["albumartist"]; ok && v != "" {
		body = append(body, TextFrameVersion(ver, "TPE2", v)...)
	}
	if len(cover) > 0 {
		body = append(body, APICFrameVersion(ver, cover)...)
	}
	if uslt != nil && strings.TrimSpace(*uslt) != "" {
		body = append(body, usltFrameVersion(ver, *uslt)...)
	}
	for k, v := range texts {
		// 只补上面没有显式写过的字段：albumartist 已写成 TPE2，cover/lyrics
		// 走专用帧，不能再用 TXXX 复制一份。
		if k == "title" || k == "artist" || k == "album" || k == "albumartist" ||
			k == "cover" || k == "lyrics" || v == "" || IsLyricField(k) {
			continue
		}
		body = append(body, txxxFrameVersion(ver, k, v)...)
	}
	var tag []byte
	tag = append(tag, "ID3"...)
	tag = append(tag, ver, 0, 0) // 保留源主版本，无扩展标志/footer。
	ss := len(body)
	if ss > 0x0FFFFFFF {
		return fmt.Errorf("ID3 标签体超过 28 位上限：%d 字节", ss)
	}
	tag = append(tag, byteFromInt(ss>>21)&0x7F, byteFromInt(ss>>14)&0x7F, byteFromInt(ss>>7)&0x7F, byteFromInt(ss)&0x7F)
	tag = append(tag, body...)
	st, err := src.Stat()
	if err != nil {
		return err
	}
	audioBytes := st.Size() - int64(audioStart)
	if audioBytes < 0 {
		return errors.New("ID3 标签长度超过文件实际大小，已拒绝写入")
	}
	// 文件尾如果有 ID3v1，那 128 字节要先从音频正文里扣掉，再用新值重写，
	// 否则老播放器/车机仍显示旧标题。
	v1, hasV1 := readID3v1(path)
	copyBytes := audioBytes
	if hasV1 {
		copyBytes -= 128
		if copyBytes < 0 {
			return errors.New("ID3v1 标签长度超过文件实际大小，已拒绝写入")
		}
	}
	return writeAtomicStream(path, func(w io.Writer) error {
		if _, err := w.Write(tag); err != nil {
			return err
		}
		// 无 ID3v2 时 audioStart 为 0，但上面读标签头已把文件偏移推到 10；
		// 必须显式 Seek 回标签结束处，否则会把文件开头 10 字节音频丢掉（P0）。
		if _, err := src.Seek(int64(audioStart), io.SeekStart); err != nil {
			return err
		}
		n, err := io.CopyN(w, src, copyBytes)
		if err != nil {
			return err
		}
		// 第二道保险：实际搬过来的音频字节数必须等于「原文件大小 - 标签长度」，
		// 少一个字节也不提交，避免截断型损坏被 verifyStagedTags 放过。
		if n != copyBytes {
			return fmt.Errorf("音频数据长度不符（实际 %d 字节，应为 %d），已放弃提交", n, copyBytes)
		}
		if hasV1 {
			if _, err := w.Write(buildID3v1(v1, texts)); err != nil {
				return err
			}
		}
		// Windows 上打开着的文件不能 rename；复制完必须先关源文件。
		return src.Close()
	})
}

// apicReplaceable 判断这条 APIC（封面）帧是否可以被新封面覆盖。
// APIC 体：编码(1) + MIME(0结尾) + 描述(0结尾) + 图片类型(1) + 图片数据。
// 3=front cover，0=other 会被替换；封底(4)、内页(5)、艺人照(8) 等保留。
func apicReplaceable(body []byte) bool {
	if len(body) < 4 {
		return true
	}
	pos := 1
	for ; pos < len(body); pos++ {
		if body[pos] == 0 {
			pos++
			break
		}
	}
	if pos >= len(body) {
		return true
	}
	// APIC 顺序是 mime NUL → pictureType(1) → description，pictureType 紧跟
	// mime 终止符。以前按 description 解析，会把图片首字节当成类型，
	// 旧封面永远判成「不可替换」，替换后留下两个 APIC。
	pt := body[pos]
	return pt == 3 || pt == 0
}

func SplitFrames(body []byte, ver byte) []id3Frame {
	var out []id3Frame
	pos := 0
	for pos+10 <= len(body) {
		id := string(body[pos : pos+4])
		if strings.Trim(id, "\x00") == "" {
			break
		}
		var size int
		if ver >= 4 {
			size = Syncsafe(body[pos+4 : pos+8])
		} else {
			size = int(binary.BigEndian.Uint32(body[pos+4 : pos+8]))
		}
		pos += 10
		if size < 0 || pos+size > len(body) {
			break
		}
		out = append(out, id3Frame{ID: id, Body: body[pos : pos+size]})
		pos += size
	}
	return out
}
