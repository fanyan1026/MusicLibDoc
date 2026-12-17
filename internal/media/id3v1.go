package media

// ID3v1 尾部标签：ID3v2 只覆盖新播放器，车机和老播放器读的是文件最后 128 字节的
// "TAG" 块。只改 ID3v2 时，老播放器会一直显示旧标题（用户清空的字段还会"复活"）。

import (
	"bytes"
	"io"
	"os"
	"strings"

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
// ID3v1 的字符段没有编码字段，读侧（ParseID3v1 兜底）按 gb18030 解，写侧以前
// 直接塞 UTF-8 原始字节：中文车机按 gb18030 解出来是乱码，而且按字节截断会把
// 一个汉字切成两半。这里按 rune 逐个编码，超长时在最靠后的完整字符处截断。
func id3v1Field(v string) [30]byte {
	var out [30]byte
	v = strings.TrimSpace(v)
	n := 0
	for _, r := range v {
		b := []byte(string(r))
		if r > 0x7F {
			if enc, ok := core.EncodeWith(b, "gb18030"); ok {
				b = enc
			}
		}
		if n+len(b) > len(out) {
			break
		}
		copy(out[n:], b)
		n += len(b)
	}
	return out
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
