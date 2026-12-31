package tagio

// 标签库适配层：项目里只有这个包可以直接引用 github.com/hanxi/tag。
// 上层使用 Meta / WriteOptions 这组领域类型，不接触第三方库的 Metadata、
// WriteOptions、Picture 和 Field 常量。格式差异、库的增量写语义都收在这里。

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	mltag "github.com/hanxi/tag"
)

// Picture 是要写入或读出的封面图。
type Picture struct {
	MIMEType string
	Data     []byte
}

// Meta 是读取标签后的统一结果。Raw 保留库原始键值，供 WAV/APE 取
// sample_rate / bits_per_sample / channels 等技术参数。
type Meta struct {
	Path        string
	Size        int64
	MTime       int64
	Title       string
	Artist      string
	AlbumArtist string
	Album       string
	Comment     string
	Year        int
	Genre       string
	Language    string
	Style       string
	Track       int
	TrackTotal  int
	Disc        int
	DiscTotal   int
	Lyrics      string
	Duration    time.Duration
	BitRate     int
	SampleRate  int
	Picture     *Picture
	Raw         map[string]interface{}
}

// Field 是项目自己的标签字段名，和库的 Field 常量解耦。
type Field string

const (
	FieldTitle       Field = "title"
	FieldArtist      Field = "artist"
	FieldAlbum       Field = "album"
	FieldAlbumArtist Field = "albumartist"
	FieldYear        Field = "year"
	FieldGenre       Field = "genre"
	FieldTrack       Field = "track"
	FieldDisc        Field = "disc"
	FieldLanguage    Field = "language"
	FieldStyle       Field = "style"
	FieldLyrics      Field = "lyrics"
	FieldCover       Field = "cover"
	// 说明：底层写入库只暴露读取 Comment()，没有可清的 comment Field 常量，
	// 因此这里不导出 FieldComment（避免出现 clearFieldMap/IsKnownField 都不认识
	// 的“看起来可写”的字段）。
)

// ClearField 是显式清空字段的领域名。保留别名是为了让写标签调用点
// 继续用 ClearXxx 表达“清空”，底层字段定义仍然只有 Field 一套。
type ClearField = Field

const (
	ClearTitle       = FieldTitle
	ClearArtist      = FieldArtist
	ClearAlbum       = FieldAlbum
	ClearAlbumArtist = FieldAlbumArtist
	ClearYear        = FieldYear
	ClearGenre       = FieldGenre
	ClearTrack       = FieldTrack
	ClearDisc        = FieldDisc
	ClearLanguage    = FieldLanguage
	ClearStyle       = FieldStyle
	ClearLyrics      = FieldLyrics
	ClearCover       = FieldCover
)

var clearFieldMap = map[Field]string{
	FieldTitle:       mltag.FieldTitle,
	FieldArtist:      mltag.FieldArtist,
	FieldAlbum:       mltag.FieldAlbum,
	FieldAlbumArtist: mltag.FieldAlbumArtist,
	FieldYear:        mltag.FieldYear,
	FieldGenre:       mltag.FieldGenre,
	FieldTrack:       mltag.FieldTrack,
	FieldDisc:        mltag.FieldDisc,
	FieldLanguage:    mltag.FieldLanguage,
	FieldStyle:       mltag.FieldStyle,
	FieldLyrics:      mltag.FieldLyrics,
	FieldCover:       mltag.FieldPicture,
}

// WriteOptions 是增量写标签的领域参数。零值字段表示“不修改”，
// 显式清空必须放进 ClearFields。
type WriteOptions struct {
	Incremental bool
	Title       string
	Artist      string
	Album       string
	AlbumArtist string
	Year        int
	Genre       string
	Language    string
	Style       string
	Track       string
	Disc        string
	Lyrics      string
	Picture     *Picture
	CustomTags  map[string]string
	ClearFields []ClearField
}

// readTagFile 第三方标签解析入口；测试可注入 panic 覆盖内部异常兜底分支。
var readTagFile = mltag.ReadFrom

// Read 读取一个音频文件的标签。句柄、stat 和库调用都留在本包内，
// 上层拿到的是一份与库类型无关的 Meta。
func Read(path string) (meta *Meta, err error) {
	defer func() {
		if r := recover(); r != nil {
			meta = nil
			err = fmt.Errorf("标签库读取文件时发生内部异常：%v", r)
		}
	}()
	f, err := os.Open(path) // #nosec G304 -- path 为已入库音频文件，API 层入口已做音乐根目录校验
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	m, err := readTagFile(f)
	if err != nil {
		return nil, err
	}
	track, trackTotal := m.Track()
	disc, discTotal := m.Disc()
	meta = &Meta{
		Path:        path,
		Size:        st.Size(),
		MTime:       st.ModTime().Unix(),
		Title:       m.Title(),
		Artist:      m.Artist(),
		AlbumArtist: m.AlbumArtist(),
		Album:       m.Album(),
		Comment:     m.Comment(),
		Year:        m.Year(),
		Genre:       m.Genre(),
		Language:    m.Language(),
		Style:       m.Style(),
		Track:       track,
		TrackTotal:  trackTotal,
		Disc:        disc,
		DiscTotal:   discTotal,
		Lyrics:      m.Lyrics(),
		Duration:    m.Duration(),
		BitRate:     m.BitRate(),
		SampleRate:  m.SampleRate(),
		Raw:         m.Raw(),
	}
	if pic := m.Picture(); pic != nil {
		meta.Picture = &Picture{MIMEType: pic.MIMEType, Data: pic.Data}
	}
	return meta, nil
}

// Validate 只验证文件能被标签库重新解析，用于写入 staging 后的回读检查。
// 第三方库遇到畸形容器（如 FLAC 帧头参数为 0）可能触发除零等 panic，
// 这里必须兜成普通错误，不能让一次坏文件回读拖垮整个服务进程。
func Validate(path string) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("标签库校验文件时异常：%v", r)
		}
	}()
	f, err := os.Open(path) // #nosec G304 -- path 为本次写入的 staging 文件
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = readTagFile(f)
	return err
}

// Write 执行一次增量标签写入。库的 Field 常量和 Picture 类型在本函数里映射，
// 上层只传领域字段。
func Write(path string, opts WriteOptions) error {
	lib := mltag.WriteOptions{Incremental: opts.Incremental}
	lib.Title = opts.Title
	lib.Artist = opts.Artist
	lib.Album = opts.Album
	lib.AlbumArtist = opts.AlbumArtist
	lib.Year = opts.Year
	lib.Genre = opts.Genre
	lib.Language = opts.Language
	lib.Style = opts.Style
	lib.Track = opts.Track
	lib.Disc = opts.Disc
	lib.Lyrics = opts.Lyrics
	if opts.Picture != nil {
		lib.Picture = &mltag.Picture{MIMEType: opts.Picture.MIMEType, Data: opts.Picture.Data}
	}
	if len(opts.CustomTags) > 0 {
		lib.CustomTags = make(map[string]string, len(opts.CustomTags))
		for k, v := range opts.CustomTags {
			lib.CustomTags[k] = v
		}
	}
	for _, field := range opts.ClearFields {
		libField, ok := clearFieldMap[field]
		if !ok {
			return &Error{
				Kind:    KindUnsupportedField,
				Op:      "write",
				Format:  strings.ToLower(filepath.Ext(path)),
				Field:   string(field),
				Message: fmt.Sprintf("未知的清空字段：%q", field),
			}
		}
		lib.ClearFields = append(lib.ClearFields, libField)
	}
	return mltag.WriteTag(path, lib)
}

// IsUnsupportedWrite 报告库是否明确拒绝当前容器/字段组合。
// 上层只在 staging 上用这个判断决定是否走旧 writer 修复，不吞普通 IO 错误。
func IsUnsupportedWrite(err error) bool {
	return errors.Is(err, mltag.ErrUnsupportedWrite)
}
