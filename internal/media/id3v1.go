package media

// ID3v1 尾部标签：ID3v2 只覆盖新播放器，车机和老播放器读的是文件最后 128 字节的
// "TAG" 块。只改 ID3v2 时，老播放器会一直显示旧标题（用户清空的字段还会"复活"）。

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

type id3v1Tag struct {
	title, artist, album, year, comment [30]byte
	commentLen                          int // 28 或 30（28 时后面跟 track 字节）
	track                               byte
	genre                               byte
}

// readID3v1 读取文件末尾的 ID3v1 标签；不存在时 ok=false。
func readID3v1(path string) (id3v1Tag, bool) {
	var t id3v1Tag
	f, err := os.Open(path) // #nosec G304 -- path 为已入库音频文件，写回前由调用方做音乐根目录校验
	if err != nil {
		return t, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() < 128 {
		return t, false
	}
	buf := make([]byte, 128)
	if _, err := f.Seek(st.Size()-128, io.SeekStart); err != nil {
		return t, false
	}
	if _, err := io.ReadFull(f, buf); err != nil {
		return t, false
	}
	if string(buf[:3]) != "TAG" {
		return t, false
	}
	copy(t.title[:], buf[3:33])
	copy(t.artist[:], buf[33:63])
	copy(t.album[:], buf[63:93])
	copy(t.year[:], buf[93:97])
	copy(t.comment[:], buf[97:127])
	// v1.1 的布局是 comment(28) + 0x00 + track + genre：第 125 字节是分隔符，
	// 曲目号在第 126 字节。以前取 buf[125]（分隔符）导致曲目号恒为 0。
	t.track = buf[126]
	// 按规范判 v1.1：第 125 字节是 0 分隔符且曲目号非 0。两者都为 0 时是
	// v1.0 的 30 字节注释（末尾常带 0 填充），仍按 30 字节处理，别吞掉注释尾巴。
	// v1.1 track=0 与 v1.0 注释末字节为 0 在字节层面完全相同，格式本身无法
	// 区分；这里始终按 v1.0 保留 30 字节注释，写回不会损坏文件。
	if buf[125] == 0 && buf[126] != 0 {
		t.commentLen = 28
	} else {
		t.commentLen = 30
	}
	t.genre = buf[127]
	return t, true
}

// id3v1Field 把文本编码成 ID3v1 的 30 字节字段。
// ID3v1 的字符段没有编码字段：西欧语言按 ISO-8859-1 单字节写入，中文等 CJK
// 按 gb18030 写入，其他文字用 UTF-8 兜底；按 rune 逐个编码，超长时在最靠后的
// 完整字符处截断，不能把一个汉字切成两半。
func id3v1Field(v string) [30]byte {
	var out [30]byte
	v = strings.TrimSpace(v)
	mode := id3v1Encoding(v)
	n := 0
	for _, r := range v {
		var b []byte
		switch mode {
		case "latin1":
			// id3v1Encoding 只有全部 rune 都 <= unicode.MaxLatin1 时才返回 latin1。
			b = []byte{byte(r)} // #nosec G115 -- latin1 分支已保证 r 在 0..255 之间，转换不会溢出
		case "gb18030":
			if enc, ok := core.EncodeWith([]byte(string(r)), "gb18030"); ok {
				b = enc
			} else {
				b = []byte(string(r))
			}
		default:
			b = []byte(string(r))
		}
		if n+len(b) > len(out) {
			break
		}
		copy(out[n:], b)
		n += len(b)
	}
	return out
}

// id3v1Encoding 决定 ID3v1 字段的写入编码：全部在 Latin-1 范围内就用单字节
// （英/德/法等老车机按 ISO-8859-1 解），含 CJK 用 gb18030，其余用 UTF-8。
func id3v1Encoding(v string) string {
	allLatin1, cjk := true, false
	for _, r := range v {
		if r > unicode.MaxLatin1 {
			allLatin1 = false
		}
		if isID3CJK(r) {
			cjk = true
		}
	}
	if allLatin1 {
		return "latin1"
	}
	if cjk {
		return "gb18030"
	}
	return "utf-8"
}

func isID3CJK(r rune) bool {
	return unicode.Is(unicode.Han, r) ||
		(r >= 0x3040 && r <= 0x30FF) || // 平假名/片假名
		(r >= 0xAC00 && r <= 0xD7AF) // 韩文音节
}

// decodeID3v1Text 解码没有编码标记的 ID3v1 字段：合法 UTF-8（含纯 ASCII）优先，
// 其次按高字节密度区分 GB18030 中文与 ISO-8859-1 西欧文本，中文只作兜底。
func decodeID3v1Text(b []byte) string {
	b = bytes.TrimRight(b, "\x00 ")
	if len(b) == 0 {
		return ""
	}
	if utf8.Valid(b) {
		return string(b)
	}
	high := 0
	for _, c := range b {
		if c >= 0x80 {
			high++
		}
	}
	if gb, ok := core.DecodeWith(b, "gb18030"); ok && !strings.ContainsRune(gb, '\ufffd') {
		cjk := 0
		for _, r := range gb {
			if isID3CJK(r) {
				cjk++
			}
		}
		// 真中文/CJK 通常每个字占两个高字节；西欧重音字符（如 Ü=0xDC）
		// 紧跟 ASCII 字母也会被 GB18030 解成一个孤立汉字，但高字节只有 1 个。
		if cjk > 0 && high*4 >= cjk*7 {
			return gb
		}
	}
	runes := make([]rune, len(b))
	for i, c := range b {
		runes[i] = rune(c)
	}
	return string(runes)
}

// buildID3v1 用新的标题/歌手/专辑生成 128 字节标签，其余字段沿用旧值。
func buildID3v1(old id3v1Tag, texts map[string]string) []byte {
	t := old
	if v, ok := texts["title"]; ok {
		t.title = id3v1Field(v)
	}
	if v, ok := texts["artist"]; ok {
		t.artist = id3v1Field(v)
	}
	if v, ok := texts["album"]; ok {
		t.album = id3v1Field(v)
	}
	var b bytes.Buffer
	b.WriteString("TAG")
	b.Write(t.title[:])
	b.Write(t.artist[:])
	b.Write(t.album[:])
	b.Write(t.year[:4]) // ID3v1 的年份字段只有 4 字节，多余的别写出去
	b.Write(t.comment[:t.commentLen])
	if t.commentLen == 28 {
		// v1.1 必须补齐 128 字节：comment(28) + 0x00 分隔符 + track + genre。
		// 以前漏了分隔符，只写 127 字节，文件比原来短 1 字节，末尾 "TAG" 窗口
		// 整体错位，写一次 v1 标签就永久读不出来。
		b.WriteByte(0)
		b.WriteByte(t.track)
	}
	b.WriteByte(t.genre)
	return b.Bytes()
}

// syncMP3ID3v1 在正常标签写入完成后同步文件尾部的 ID3v1，避免老播放器/车机
// 仍读取旧标题或已清空字段。没有 ID3v1 的文件不新增；只更新 v1 支持的文本字段。
func syncMP3ID3v1(path string, plan tagPlan) error {
	v1, ok := readID3v1(path)
	if !ok {
		return nil
	}
	texts := map[string]string{}
	for _, key := range []string{"title", "artist", "album"} {
		if v, ok := plan.updates[key]; ok {
			texts[key] = v
		}
		for _, clearKey := range plan.clear {
			if clearKey == key {
				texts[key] = ""
			}
		}
	}
	if len(texts) == 0 {
		return nil
	}
	tag := buildID3v1(v1, texts)
	f, err := os.OpenFile(path, os.O_RDWR, 0) // #nosec G304 -- path 为本次写入的 staging 文件
	if err != nil {
		return fmt.Errorf("同步 MP3 ID3v1 标签失败: %w", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return fmt.Errorf("读取 MP3 文件状态失败: %w", err)
	}
	if st.Size() < 128 {
		return errors.New("MP3 尾部 ID3v1 标签长度异常")
	}
	if len(tag) != 128 {
		return fmt.Errorf("生成的 MP3 ID3v1 标签长度异常：%d", len(tag))
	}
	if _, err := f.WriteAt(tag, st.Size()-128); err != nil {
		return fmt.Errorf("写入 MP3 ID3v1 标签失败: %w", err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("同步 MP3 ID3v1 标签失败: %w", err)
	}
	return nil
}
