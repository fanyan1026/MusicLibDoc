// Package tagio 维护音频格式能力表与标签字段约定。
package tagio

// 格式能力表：扫描准入、读取、写入、可写字段都从这里取，避免扫描层、
// 写入预检和前端各维护一套格式名单。表里的能力按当前产品行为记录，
// 不按底层标签库“理论上支持什么”记录；放开新格式时只改这张表。

import "strings"

// Caps 描述一种扩展名在当前产品里的能力。
type Caps struct {
	Ext        string
	Name       string
	Scan       bool
	Read       bool
	Write      bool
	Writable   []Field
	Cover      bool
	CustomTags bool
}

// CanWrite 报告某个文本字段是否允许写入/清空。
func (c Caps) CanWrite(field Field) bool {
	for _, f := range c.Writable {
		if f == field {
			return true
		}
	}
	return false
}

// IsKnownField 判断字段是否属于能力表直接管理的规范字段。
// 不在表里的键按自定义标签处理。
func IsKnownField(field Field) bool {
	switch field {
	case FieldTitle, FieldArtist, FieldAlbum, FieldAlbumArtist,
		FieldYear, FieldGenre, FieldTrack, FieldDisc,
		FieldLanguage, FieldStyle, FieldLyrics:
		return true
	default:
		return false
	}
}

var textFields = []Field{
	FieldTitle, FieldArtist, FieldAlbum, FieldAlbumArtist,
	FieldYear, FieldGenre, FieldTrack, FieldDisc,
	FieldLanguage, FieldStyle,
}

var textAndLyricsFields = append(append([]Field(nil), textFields...), FieldLyrics)

var titleArtistFields = []Field{FieldTitle, FieldArtist}

var capsTable = map[string]Caps{
	".flac": {Name: "FLAC", Scan: true, Read: true, Write: true, Writable: textAndLyricsFields, Cover: true, CustomTags: true},
	".mp3":  {Name: "MP3", Scan: true, Read: true, Write: true, Writable: textAndLyricsFields, Cover: true, CustomTags: true},
	".m4a":  {Name: "M4A", Scan: true, Read: true, Write: true, Writable: textAndLyricsFields, Cover: true, CustomTags: true},
	".m4b":  {Name: "M4B", Scan: false, Read: true, Write: true, Writable: textAndLyricsFields, Cover: true, CustomTags: true},
	".mp4":  {Name: "MP4", Scan: false, Read: true, Write: true, Writable: textAndLyricsFields, Cover: true, CustomTags: true},
	".wav":  {Name: "WAV", Scan: true, Read: true, Write: true, Writable: textAndLyricsFields, Cover: true, CustomTags: true},
	".ape":  {Name: "APE", Scan: true, Read: true, Write: true, Writable: textAndLyricsFields, Cover: true, CustomTags: true},
	".dsf":  {Name: "DSF", Scan: true, Read: true, Write: true, Writable: textAndLyricsFields, Cover: true, CustomTags: true},
	".dff":  {Name: "DFF", Scan: true, Read: true, Write: true, Writable: titleArtistFields, Cover: false, CustomTags: false},

	// 当前产品只读，库里即使有写入实现也不在这里放行。
	".ogg":  {Name: "OGG", Scan: true, Read: true, Write: false},
	".opus": {Name: "OPUS", Scan: true, Read: true, Write: false},
	".oga":  {Name: "OGG", Scan: true, Read: true, Write: false},
	".wma":  {Name: "WMA", Scan: true, Read: true, Write: false},
	".asf":  {Name: "ASF", Scan: true, Read: true, Write: false},
}

// CapsFor 返回扩展名对应的能力。未知扩展名返回零能力，便于调用方直接拒绝。
func CapsFor(ext string) Caps {
	ext = normalizeExt(ext)
	if c, ok := capsTable[ext]; ok {
		c.Ext = ext
		c.Writable = append([]Field(nil), c.Writable...)
		return c
	}
	return Caps{Ext: ext, Name: strings.ToUpper(strings.TrimPrefix(ext, "."))}
}

// ScanExtensions 返回扫描入库准入的扩展名集合。store 的 audioExt 从这里派生，
// 不再单独维护一份名单。
func ScanExtensions() map[string]bool {
	out := make(map[string]bool, len(capsTable))
	for ext, c := range capsTable {
		if c.Scan {
			out[ext] = true
		}
	}
	return out
}

func normalizeExt(ext string) string {
	ext = strings.ToLower(strings.TrimSpace(ext))
	if ext == "" {
		return ""
	}
	if !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	return ext
}
