package scan

// 封面 URL 与内嵌封面：曲库外封面引用落盘、按批次提交。
import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strconv"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// CoverURL 返回专辑封面 URL。先搜目录独立文件，目录没有时兜底从音频文件内嵌封面读取。
func CoverURL(albumID, dir string, top bool, tracks []model.Track) string {
	return coverURLForCandidates(albumID, dir, top, coverEmbeddedInputsOfTracks(tracks), legacyCoverRefByID)
}

func coverURL(albumID, dir string, top bool, tracks []map[string]any, refs *legacyCoverRefBatch) string {
	save := legacyCoverRefByID
	if refs != nil {
		save = refs.save
	}
	return coverURLForCandidates(albumID, dir, top, coverEmbeddedInputsOfRaw(tracks), save)
}

func coverURLForCandidates(albumID, dir string, top bool, tracks []coverEmbeddedInput, save func(id, path string) bool) string {
	cover := FindCover(dir, top)
	if cover == "" {
		cover = coverFromEmbeddedCandidates(tracks, save)
	}
	if cover == "" {
		if len(tracks) == 0 {
			return ""
		}
		// 老库里可能因为旧版缩略图逻辑丢过内嵌封面路径。这里仍给出封面地址，
		// 由 /api/cover 按需从音频里读取内嵌图；没有图的专辑会 404，前端回退占位符。
		return "/api/cover?album=" + albumID + "&v=0"
	}
	mt := "0"
	if h := CoverHashOfPath(cover); h != "" {
		// 内容寻址封面：用内容哈希做版本号，换封面后 URL 必然变化，
		// 不会被浏览器按 immutable 长缓存锁在旧图上。
		mt = h
	} else if mod, ok := coverFileMod(cover); ok && mod != 0 {
		// 纳秒级版本号：同一秒内替换封面时浏览器不会继续拿旧的缓存图。
		mt = strconv.FormatInt(mod, 10)
	}
	return "/api/cover?album=" + albumID + "&v=" + mt
}

// CoverFromEmbedded 从专辑曲目中取第一首有内嵌封面的 track，落地成缓存并返回路径。
// 单曲请求立即回写引用；buildLibrary 传入 batch，整份视图只批量写库一次。
func CoverFromEmbedded(tracks []model.Track) string {
	return coverFromEmbeddedCandidates(coverEmbeddedInputsOfTracks(tracks), legacyCoverRefByID)
}

func coverFromEmbedded(tracks []map[string]any, refs *legacyCoverRefBatch) string {
	save := legacyCoverRefByID
	if refs != nil {
		save = refs.save
	}
	return coverFromEmbeddedCandidates(coverEmbeddedInputsOfRaw(tracks), save)
}

type coverEmbeddedInput struct {
	ID           string
	Path         string
	EmbeddedPath string
	Embedded     any
}

func coverEmbeddedInputsOfTracks(tracks []model.Track) []coverEmbeddedInput {
	out := make([]coverEmbeddedInput, 0, len(tracks))
	for _, t := range tracks {
		out = append(out, coverEmbeddedInput{
			ID: t.ID, Path: t.Path,
			EmbeddedPath: core.Str(t.Extra["cover_embedded_path"]),
			Embedded:     t.Extra["cover_embedded"],
		})
	}
	return out
}

func coverEmbeddedInputsOfRaw(tracks []map[string]any) []coverEmbeddedInput {
	out := make([]coverEmbeddedInput, 0, len(tracks))
	for _, t := range tracks {
		out = append(out, coverEmbeddedInput{
			ID: core.Str(t["id"]), Path: core.Str(t["path"]),
			EmbeddedPath: core.Str(t["cover_embedded_path"]),
			Embedded:     t["cover_embedded"],
		})
	}
	return out
}

func coverFromEmbeddedCandidates(tracks []coverEmbeddedInput, save func(id, path string) bool) string {
	if len(tracks) == 0 {
		return ""
	}
	for _, t := range tracks {
		// 新格式：cover_embedded_path = 落地文件路径（string）
		if p := t.EmbeddedPath; p != "" {
			if st, err := os.Stat(p); err == nil && st.Size() > 0 {
				return p
			}
		}
		// 兼容旧库：cover_embedded 是 []byte，json roundtrip 后变成 base64 string
		// 或 []interface{}。此时就地落地文件 + 回写路径。
		var data []byte
		switch v := t.Embedded.(type) {
		case []byte:
			data = v
		case []interface{}:
			buf := make([]byte, 0, len(v))
			for _, x := range v {
				if n, ok := x.(float64); ok {
					buf = append(buf, byte(n))
				}
			}
			data = buf
		case string:
			// json.Unmarshal([]byte) → base64 string
			if b, err := base64.StdEncoding.DecodeString(v); err == nil {
				data = b
			}
		}
		if len(data) == 0 || len(data) > 200*1024 {
			// 旧库内存兜底仍用 200KB 上限：这里要把整张图读进内存，阈值不能
			// 直接按新扫描路径的 1MiB 改，否则旧库首屏可能一次解压上千张大图。
			continue
		}
		path := embeddedCoverPathIn(filepath.Dir(t.Path), data)
		if st, err := os.Stat(path); err == nil && st.Size() > 0 {
			// 文件已存在也必须补写曲库引用：否则 GC 看不到这条引用，
			// 会反复把它当无引用删掉，下次视图又重建，形成无效写盘。
			if save(t.ID, path) {
				return path
			}
			continue
		}
		if err := media.WriteCoverFileAtomic(path, data); err == nil {
			if save(t.ID, path) {
				return path
			}
		}
	}
	return ""
}

// legacyCoverRefBatch 收集视图构建期间的旧库封面引用。每个文件从选中起
// 保持 pin，整份视图完成后一次 UpdateTracks，避免「专辑数 × 全库深拷贝」。
type legacyCoverRefBatch struct {
	refs map[string]string
	pins []func()
}

func newLegacyCoverRefBatch() *legacyCoverRefBatch {
	return &legacyCoverRefBatch{refs: map[string]string{}}
}

// coverRefWritable 判断这条记录现在还能不能补写内嵌封面引用。视图构建到批量
// 写库之间用户可能刚手工换过封面：当前记录已经有别的路径/哈希时必须让用户
// 的选择优先，不能再把旧缓存路径覆盖回去。
func coverRefWritable(rec model.Track, path string) bool {
	hash := CoverHashOfPath(path)
	if cur := core.Str(rec.Extra["cover_hash"]); cur != "" && cur != hash {
		return false
	}
	if cur := core.Str(rec.Extra["cover_embedded_path"]); cur != "" && cur != path {
		return false
	}
	return true
}

// legacyCoverRefByID 单曲请求立即回写引用，并在写库完成前 pin 住文件。
func legacyCoverRefByID(id, path string) bool {
	unpin := media.PinCoverPath(path)
	if unpin == nil {
		return false
	}
	defer unpin()
	if id == "" {
		return false
	}
	found := false
	err := store.DbChange(func(lib *model.Library, ch *store.Change) {
		tr, ok := lib.Tracks[id]
		if !ok {
			return
		}
		found = true
		// 用户在这期间手工改过封面时保留用户的选择，不回退成旧缓存路径。
		if !coverRefWritable(tr, path) {
			return
		}
		tr.SetExtra("cover_embedded_path", path)
		tr.SetExtra("cover_hash", CoverHashOfPath(path))
		ch.SetTrack(id, tr)
	})
	return err == nil && found
}

func (b *legacyCoverRefBatch) save(id, path string) bool {
	if b == nil {
		return legacyCoverRefByID(id, path)
	}
	if id == "" {
		return false
	}
	if _, exists := b.refs[id]; exists {
		return true
	}
	unpin := media.PinCoverPath(path)
	if unpin == nil {
		return false
	}
	b.refs[id] = path
	b.pins = append(b.pins, unpin)
	return true
}

func (b *legacyCoverRefBatch) flush() {
	if b == nil || len(b.refs) == 0 {
		return
	}
	err := store.DbChange(func(lib *model.Library, ch *store.Change) {
		for id, path := range b.refs {
			tr, ok := lib.Tracks[id]
			if !ok {
				continue
			}
			if !coverRefWritable(tr, path) {
				continue
			}
			tr.SetExtra("cover_embedded_path", path)
			tr.SetExtra("cover_hash", CoverHashOfPath(path))
			ch.SetTrack(id, tr)
		}
	})
	if err != nil {
		store.Logf("WARN", "Failed to write back old-library cover references in bulk: "+err.Error())
	}
}

func (b *legacyCoverRefBatch) release() {
	if b == nil {
		return
	}
	for _, unpin := range b.pins {
		unpin()
	}
	b.pins = nil
}
