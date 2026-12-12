package media

// 标签写回：把标题/艺人/专辑、内嵌歌词与封面写进 FLAC / MP3 / M4A / WAV / APE / DSF / DFF。
// DFF 仅支持标题/歌手（DIIN/DITI、DIIN/DIAR）。
// 写入前统一按路径加锁，避免候选保存、自动下载与手动修复并发 last-wins。

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"github.com/fanyan1026/MusicLibDoc/internal/tagio"
)

// WriteAudioTags 写 FLAC / MP3 标签。updates 为要改的文本字段；lyrics 非 nil 时写内嵌歌词，
// 并清掉所有其它含 LYRIC 的字段（只留一份 LYRICS）。
func WriteAudioTags(path string, updates map[string]string, lyrics *string, clearLyricLike bool) error {
	return WriteAudioTagsWithCover(path, updates, nil, lyrics, clearLyricLike)
}

func WriteAudioTagsWithCover(path string, updates map[string]string, cover []byte, lyrics *string, clearLyricLike bool) error {
	err := writeAudioTagsWithCover(path, updates, cover, lyrics, clearLyricLike)
	return wrapWriteError(err, strings.ToLower(filepath.Ext(path)))
}

// wrapWriteError 把写入管线里的普通错误统一归为 write_failed；预检阶段
// 已经带明确语义的错误（格式/字段不支持、值非法）原样透传。回读失败虽然
// 来自 ReadAudio，但它发生在写入提交前，对外仍应算写失败，不能报成 read_failed。
func wrapWriteError(err error, format string) error {
	if err == nil {
		return nil
	}
	switch tagio.KindOf(err) {
	case tagio.KindUnsupportedFormat, tagio.KindUnsupportedField, tagio.KindInvalidValue,
		tagio.KindIO:
		return err
	}
	// staging、rename、sync 等文件系统失败的根因是 *os.PathError；这类错误
	// 单独标成 io，前端可以提示「磁盘/权限/网络存储」而不是笼统的写失败。
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return &tagio.Error{
			Kind:    tagio.KindIO,
			Op:      "write",
			Format:  format,
			Message: err.Error(),
			Cause:   err,
		}
	}
	return &tagio.Error{
		Kind:    tagio.KindWriteFailed,
		Op:      "write",
		Format:  format,
		Message: err.Error(),
		Cause:   err,
	}
}

func writeAudioTagsWithCover(path string, updates map[string]string, cover []byte, lyrics *string, clearLyricLike bool) error {
	realPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	unlock := store.LockPath(realPath)
	defer unlock()

	plan, err := buildTagPlan(realPath, updates, cover, lyrics, clearLyricLike)
	if err != nil {
		return err
	}
	before, err := os.Stat(realPath)
	if err != nil {
		return err
	}

	// 所有修改都发生在同目录 staging 上；原文件只在最后一步 rename 时替换。
	staging, cleanup, err := stageAudioFile(realPath)
	if err != nil {
		return err
	}
	defer cleanup()

	// MP3 歌词：库只清 USLT，不清 SYLT/歌词类 TXXX，先在 staging 上清掉旧歌词帧。
	if plan.format == ".mp3" && (plan.lyrics != nil || plan.clearLyricLike) {
		if err := stripMP3LyricFrames(staging); err != nil {
			return fmt.Errorf("清理 MP3 旧歌词失败: %w", err)
		}
	}
	// M4A 最小/缺 meta 容器：先补标准 udta/meta/ilst 布局，再交给库写标签。
	if plan.format == ".m4a" || plan.format == ".m4b" || plan.format == ".mp4" {
		need, err := needsM4ANormalize(staging)
		if err != nil {
			return fmt.Errorf("检查 M4A 容器失败: %w", err)
		}
		if need {
			if err := normalizeM4AContainer(staging); err != nil {
				return fmt.Errorf("规范化 M4A 容器失败: %w", err)
			}
		}
	}

	libraryUsed := true
	if err := writeTagsWithLibrary(staging, plan); err != nil {
		if !isRepairableLibraryError(err) {
			return fmt.Errorf("写入音频标签失败: %w", err)
		}
		// 库拒绝非标准容器（缺 MPEG 帧、缺 mvhd 的最小 M4A 等）时，
		// 只在 staging 上用旧 writer 做一次容器修复；原文件仍未被触碰。
		libraryUsed = false
		if repairErr := writeTagsWithRepair(staging, plan); repairErr != nil {
			return fmt.Errorf("写入音频标签失败: %w；回退修复也失败: %v", err, repairErr)
		}
	}
	if err := verifyStagedTags(staging, libraryUsed); err != nil {
		return err
	}
	// 硬链接 staging 靠“库必须另建新文件再改名”才能保证原件不被牵连。
	// 提交前确认 staging 已经独立；若仍是同一份数据，说明本次写入是原地改的，
	// 直接中止，不把这份结果提交上去，并让上层记审计、把该曲标成待人工确认。
	if stagingSharesOriginal(staging, realPath) {
		return errors.New("标签写入疑似原地改写了原文件（staging 与原文件仍为同一份数据），已中止提交，请检查该文件")
	}
	// rename 前把 staging 的 owner/mode 对齐原文件；库自身只 chmod，不 chown。
	store.PreserveOwner(staging, realPath)

	changed, err := sourceChanged(realPath, before)
	if err != nil {
		return err
	}
	if changed {
		return errors.New("源文件在写入期间被修改，已放弃本次写入")
	}
	// rename 只保证目录项原子，不保证内容已经落盘：掉电后可能把空的/截断的
	// staging 顶到正式路径，而原文件已被替换掉。提交前必须刷 staging 内容，
	// 刷盘失败就中止，原件保持不动。
	if err := syncStagedFile(staging); err != nil {
		return err
	}
	if err := os.Rename(staging, realPath); err != nil {
		return err
	}
	// rename 后同步父目录，让新的目录项本身也落盘。
	syncDirBestEffort(filepath.Dir(realPath))
	return nil
}

// syncStagedFile 把待提交的临时文件内容刷到磁盘。用读写句柄打开：
// 部分平台对只读句柄的 fsync 会直接失败。
func syncStagedFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("标签临时文件刷盘失败: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("标签临时文件关闭失败: %w", err)
	}
	return nil
}

// tagPlan 是进入写入管线前的归一化结果。所有格式共用同一份字段模型，
// 避免 MP3 只写三字段、M4A 只写五项之类的旧路径差异。
type tagPlan struct {
	format         string
	updates        map[string]string
	clear          []string
	cover          []byte
	lyrics         *string
	clearLyricLike bool
}

func canonicalTagKey(key string) string {
	switch key = strings.ToLower(strings.TrimSpace(key)); key {
	case "album_artist":
		return "albumartist"
	case "date":
		return "year"
	case "tracknumber":
		return "track"
	case "discnumber":
		return "disc"
	default:
		return key
	}
}

func buildTagPlan(path string, updates map[string]string, cover []byte, lyrics *string, clearLyricLike bool) (tagPlan, error) {
	format := strings.ToLower(filepath.Ext(path))
	caps := tagio.CapsFor(format)
	if !caps.Write {
		return tagPlan{}, &tagio.Error{
			Kind:    tagio.KindUnsupportedFormat,
			Op:      "write",
			Format:  format,
			Message: "暂不支持写入该格式",
		}
	}

	plan := tagPlan{
		format:         format,
		updates:        map[string]string{},
		cover:          cover,
		lyrics:         lyrics,
		clearLyricLike: clearLyricLike,
	}
	seenClear := map[string]bool{}
	clear := func(field string) {
		if field == "" || seenClear[field] {
			return
		}
		seenClear[field] = true
		plan.clear = append(plan.clear, field)
	}

	for rawKey, value := range updates {
		key := canonicalTagKey(rawKey)
		if key == "" {
			continue
		}
		if key == "lyrics" {
			value = SanitizeTagText(value, true)
			if value == "" {
				plan.clearLyricLike = true
			} else if plan.lyrics == nil {
				v := value
				plan.lyrics = &v
			}
			continue
		}
		// 标签文本统一在这里归一：调用方可能来自网页表单、接口或批量修复，
		// 含 NUL/控制符/非法 UTF-8 的值一旦写进 ID3v2.4 或 Vorbis 注释，
		// 播放器会截断甚至整帧丢弃。清空语义仍按归一后的结果判断。
		value = SanitizeTagText(value, false)
		if value == "" {
			clear(key)
			continue
		}
		plan.updates[key] = value
	}
	// 单独传入的歌词（不走 updates）也要过同一套清洗。
	if plan.lyrics != nil {
		v := SanitizeTagText(*plan.lyrics, true)
		if v == "" {
			plan.lyrics = nil
			plan.clearLyricLike = true
		} else {
			plan.lyrics = &v
		}
	}
	// 能力表是唯一判定来源：歌词/封面先看独立能力，文本字段和自定义字段
	// 再逐个检查。DFF 的字段限制也在表里，不再写一段专门的格式分支。
	if (plan.lyrics != nil || plan.clearLyricLike) && !caps.CanWrite(tagio.FieldLyrics) {
		return tagPlan{}, unsupportedTagFeature(caps, "歌词")
	}
	if len(plan.cover) > 0 && !caps.Cover {
		return tagPlan{}, unsupportedTagFeature(caps, "封面")
	}
	for key := range plan.updates {
		field := tagio.Field(key)
		if tagio.IsKnownField(field) {
			if !caps.CanWrite(field) {
				return tagPlan{}, unsupportedTagField(caps, key, false)
			}
			continue
		}
		if !caps.CustomTags {
			return tagPlan{}, unsupportedTagField(caps, key, false)
		}
	}
	for _, key := range plan.clear {
		field := tagio.Field(key)
		if tagio.IsKnownField(field) {
			if !caps.CanWrite(field) {
				return tagPlan{}, unsupportedTagField(caps, key, true)
			}
			continue
		}
		if !caps.CustomTags {
			return tagPlan{}, unsupportedTagField(caps, key, true)
		}
	}
	return plan, nil
}

func unsupportedTagFeature(caps tagio.Caps, feature string) error {
	field := tagio.FieldLyrics
	msg := fmt.Sprintf("%s 不支持写入%s", caps.Name, feature)
	if caps.Name == "DFF" {
		msg = "DFF 目前只支持写入标题和歌手，不支持歌词/封面"
	}
	if feature == "封面" {
		field = tagio.FieldCover
	}
	return &tagio.Error{
		Kind:    tagio.KindUnsupportedField,
		Op:      "write",
		Format:  caps.Ext,
		Field:   string(field),
		Message: msg,
	}
}

func unsupportedTagField(caps tagio.Caps, field string, clear bool) error {
	action := "写入"
	if clear {
		action = "清空"
	}
	msg := fmt.Sprintf("%s 不支持%s字段 %q", caps.Name, action, field)
	if caps.Name == "DFF" {
		msg = fmt.Sprintf("DFF 目前只支持%s标题和歌手，字段 %q 暂不支持", action, field)
	}
	return &tagio.Error{
		Kind:    tagio.KindUnsupportedField,
		Op:      "write",
		Format:  caps.Ext,
		Field:   field,
		Message: msg,
	}
}

// writeTagsWithLibrary 是唯一最终写标签的实现：字段映射、清空语义、
// 封面和歌词都交给 hanxi/tag 的增量写接口。
func writeTagsWithLibrary(path string, plan tagPlan) error {
	opts := tagio.WriteOptions{Incremental: true}
	for key, value := range plan.updates {
		switch key {
		case "title":
			opts.Title = value
		case "artist":
			opts.Artist = value
		case "album":
			opts.Album = value
		case "albumartist":
			opts.AlbumArtist = value
		case "year":
			var year int
			if _, err := fmt.Sscanf(value, "%d", &year); err != nil || year <= 0 {
				return &tagio.Error{
					Kind:    tagio.KindInvalidValue,
					Op:      "write",
					Format:  plan.format,
					Field:   "year",
					Message: fmt.Sprintf("年份字段无效：%q", value),
				}
			}
			opts.Year = year
		case "genre":
			opts.Genre = value
		case "track":
			opts.Track = value
		case "disc":
			opts.Disc = value
		case "language":
			opts.Language = value
		case "style":
			opts.Style = value
		default:
			if opts.CustomTags == nil {
				opts.CustomTags = map[string]string{}
			}
			opts.CustomTags[key] = value
		}
	}

	for _, key := range plan.clear {
		switch key {
		case "title":
			opts.ClearFields = append(opts.ClearFields, tagio.ClearTitle)
		case "artist":
			opts.ClearFields = append(opts.ClearFields, tagio.ClearArtist)
		case "album":
			opts.ClearFields = append(opts.ClearFields, tagio.ClearAlbum)
		case "albumartist":
			opts.ClearFields = append(opts.ClearFields, tagio.ClearAlbumArtist)
		case "year":
			opts.ClearFields = append(opts.ClearFields, tagio.ClearYear)
		case "genre":
			opts.ClearFields = append(opts.ClearFields, tagio.ClearGenre)
		case "track":
			opts.ClearFields = append(opts.ClearFields, tagio.ClearTrack)
		case "disc":
			opts.ClearFields = append(opts.ClearFields, tagio.ClearDisc)
		case "language":
			opts.ClearFields = append(opts.ClearFields, tagio.ClearLanguage)
		case "style":
			opts.ClearFields = append(opts.ClearFields, tagio.ClearStyle)
		default:
			if opts.CustomTags == nil {
				opts.CustomTags = map[string]string{}
			}
			opts.CustomTags[key] = ""
		}
	}

	if plan.lyrics != nil {
		opts.Lyrics = *plan.lyrics
		opts.ClearFields = append(opts.ClearFields, tagio.ClearLyrics)
	} else if plan.clearLyricLike {
		opts.ClearFields = append(opts.ClearFields, tagio.ClearLyrics)
	}
	if plan.lyrics != nil || plan.clearLyricLike {
		clearLyricAliases(path, &opts)
	}

	if len(plan.cover) > 0 {
		normalized, mime, err := NormalizeCoverForEmbedding(plan.cover)
		if err != nil {
			return err
		}
		opts.Picture = &tagio.Picture{MIMEType: mime, Data: normalized}
	}

	return tagio.Write(path, opts)
}

// isRepairableLibraryError 只把库明确拒绝的“非标准容器”交给 staging 修复器，
// 不把普通 IO/权限/字段错误也吞掉。
func isRepairableLibraryError(err error) bool {
	if tagio.IsUnsupportedWrite(err) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "validate rewritten metadata") ||
		strings.Contains(msg, "unexpected EOF") ||
		strings.Contains(msg, "missing MPEG audio payload")
}

// writeTagsWithRepair 在 staging 上调用旧 writer，仅用于库无法解析的最小容器。
// 它只负责把 staging 变成可提交文件；最终 rename 仍由外层统一做。
func writeTagsWithRepair(path string, plan tagPlan) error {
	if len(plan.clear) > 0 {
		return errors.New("库不支持该容器，且存在显式清空字段，拒绝回退修复")
	}
	switch plan.format {
	case ".flac":
		return UpdateFlacTags(path, plan.updates, plan.lyrics, plan.clearLyricLike, plan.cover)
	case ".mp3":
		for key := range plan.updates {
			switch key {
			case "title", "artist", "album", "albumartist":
			default:
				return fmt.Errorf("库不支持该 MP3 容器，且字段 %q 无法由回退修复写入", key)
			}
		}
		return updateMp3Tags(path, plan.updates, plan.lyrics, plan.clearLyricLike, plan.cover)
	case ".m4a", ".m4b", ".mp4":
		for key := range plan.updates {
			switch key {
			case "title", "artist", "album", "albumartist":
			default:
				return fmt.Errorf("库不支持该 M4A 容器，且字段 %q 无法由回退修复写入", key)
			}
		}
		return UpdateM4ATags(path, plan.updates, plan.lyrics, plan.clearLyricLike, plan.cover)
	default:
		return fmt.Errorf("库不支持该 %s 容器，且没有可用的回退修复器", plan.format)
	}
}

// clearLyricAliases 读取现有标签里所有“歌词类”键，用空 CustomTags 显式删除。
// hanxi/tag 的 FieldLyrics 只映射规范的 LYRICS/USLT，不会碰 UNSYNCEDLYRICS、
// SYNCLYRICS 等历史字段；这里补齐，保证写回后仍只留一份歌词。
func clearLyricAliases(path string, opts *tagio.WriteOptions) {
	info, err := ReadAudio(path)
	if err != nil {
		return
	}
	for _, lyric := range info.Lyrics {
		key := strings.TrimSpace(lyric.Key)
		// USLT/SYLT 不是 TXXX 描述，CustomTags 无法命中；FLAC/M4A 不会出现这两个键。
		if key == "" || key == "USLT" || key == "SYLT" || strings.EqualFold(key, "lyrics") {
			continue
		}
		if opts.CustomTags == nil {
			opts.CustomTags = map[string]string{}
		}
		opts.CustomTags[key] = ""
	}
}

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
