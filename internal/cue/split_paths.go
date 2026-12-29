package cue

// cue 分轨的源文件解析、输出命名与 ffmpeg 参数构造。

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// resolveAudio 在 baseDir 里按 cue 的 FILE 名找音频（大小写不敏感）。
//
// 只认 baseDir 之内的相对路径：cue 是外部文本，FILE 行可能写成
// "../../etc/passwd" 甚至绝对路径，绝不能让它把读写带出音乐目录。
func resolveAudio(baseDir, want string) string {
	dir := filepath.Clean(strings.TrimSpace(baseDir))
	if dir == "" || dir == "." {
		return ""
	}
	// cue 常在 Windows 上生成，FILE 里的路径可能带反斜杠；Linux 下反斜杠
	// 不是分隔符，不换掉会 join 出一个不存在的文件名。
	want = strings.ReplaceAll(strings.TrimSpace(want), `\`, "/")
	if want == "" || filepath.IsAbs(want) {
		return ""
	}
	rel := filepath.Clean(want)
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return ""
	}
	policy := store.NewRootPolicy([]string{dir})
	cand := filepath.Join(dir, rel)
	if !cueAudioInsideDirWithPolicy(dir, cand, policy) {
		return ""
	}
	if st, err := os.Stat(cand); err == nil && !st.IsDir() {
		return cand
	}
	// 大小写不敏感兜底：只在同目录找，不下钻。
	ents, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	base := filepath.Base(rel)
	for _, e := range ents {
		if !e.IsDir() && strings.EqualFold(e.Name(), base) {
			p := filepath.Join(dir, e.Name())
			if cueAudioInsideDirWithPolicy(dir, p, policy) {
				return p
			}
		}
	}
	return ""
}

// cueAudioInsideDir 不仅做字面相对路径判断，还解析软链/junction：
// 同目录里的 evil.flac -> 库外音频 也必须拒绝，不能只防 "../"。
// 末级文件软链同样拒绝（即使目标在目录内），与扫描器跳过文件软链的口径一致。
// findCover 复用同一套边界校验，避免自动发现的封面成为绕过入口。
func cueAudioInsideDir(dir, p string) bool {
	return cueAudioInsideDirWithPolicy(dir, p, store.NewRootPolicy([]string{dir}))
}

func cueAudioInsideDirWithPolicy(dir, p string, policy *store.RootPolicy) bool {
	if !withinDir(dir, p) {
		return false
	}
	if policy == nil {
		return false
	}
	fi, err := os.Lstat(p)
	if err != nil {
		if !store.IsPathAbsentError(err) {
			return false
		}
		// 尚不存在的回落路径（含 POSIX 下父路径为普通文件返回 ENOTDIR 的情况）
		// 没有末级软链可跟随，但父路径仍可能是库外目录软链；改校验父路径真实位置，
		// 通过后交由调用方后续 stat/报错处理，不能在 Linux/Windows 上分叉。
		return policy.CheckStrict(filepath.Dir(p)).Allow
	}
	if !policy.CheckStrict(p).Allow {
		return false
	}
	return fi.Mode()&os.ModeSymlink == 0
}

// withinDir 判断 p 是否落在 base 之内（含 base 自身），保持字面路径语义、不解析软链。
// 交给 store.RelateLexical 统一处理 CIFS/Unicode 归一化挂载上的同目录别名。
func withinDir(base, p string) bool {
	switch store.RelateLexical(p, base) {
	case store.PathInside, store.PathSame:
		return true
	}
	return false
}

func buildArgs(src, dst string, t Track, dur float64, cover string, sh *Sheet, total int) []string {
	args := []string{"-hide_banner", "-loglevel", "error", "-y"}
	if t.Start > 0 {
		// 输入侧 seek + 默认 accurate_seek：转码时定位到精确时间，不会切偏。
		args = append(args, "-ss", trimFloat(t.Start))
	}
	args = append(args, "-i", src)
	var coverArgs []string
	if cover != "" {
		coverArgs = []string{"-i", cover, "-map", "0:a:0", "-map", "1:v:0",
			"-c:v", "copy", "-disposition:v:0", "attached_pic"}
	} else {
		coverArgs = []string{"-map", "0:a:0", "-vn"}
	}
	args = append(args, coverArgs...)
	// -t 必须写在所有 -i 之后（输出侧的时长限制）。放在 -i src 后面时，
	// 它会被当成「下一个输入」的选项：带封面时 -t 落到封面输入上，音频
	// 一点没截，每轨都变成「本轨起点到整轨结尾」，标签与音频全错。
	if dur > 0 {
		args = append(args, "-t", trimFloat(dur))
	}
	args = append(args, "-c:a", "flac", "-compression_level", "8")
	// 标签：整轨标签往往只有专辑级的，逐轨的 TITLE/PERFORMER 都写进去，
	// 后面「预览整理」就是靠这些标签算路径的。
	if t.Title != "" {
		args = append(args, "-metadata", "title="+t.Title)
	}
	if t.Artist != "" {
		args = append(args, "-metadata", "artist="+t.Artist,
			"-metadata", "album_artist="+t.Artist)
	}
	// 专辑级标签也要落到每个分轨上：整理算路径要用 {年} / {专辑}，
	// 只写曲名与歌手会让「年」这一层空掉，落进错误的目录形状。
	args = append(args, "-metadata", "track="+strconv.Itoa(t.No))
	if total > 0 {
		args = append(args, "-metadata", "tracktotal="+strconv.Itoa(total))
	}
	if sh != nil {
		if sh.Album != "" {
			args = append(args, "-metadata", "album="+sh.Album)
		}
		if sh.Artist != "" && t.Artist == "" {
			args = append(args, "-metadata", "album_artist="+sh.Artist)
		}
		if sh.Date != "" {
			args = append(args, "-metadata", "date="+sh.Date)
		}
		if sh.Genre != "" {
			args = append(args, "-metadata", "genre="+sh.Genre)
		}
	}
	args = append(args, dst)
	return args
}

// findCover 按常见命名找同目录封面。
// 与音频文件同口径：末级软链一律不认，父路径也不能经软链指向目录外，
// 避免同目录里的封面软链把库外图片带进 ffmpeg 输入。
func findCover(dir string) string {
	policy := store.NewRootPolicy([]string{dir})
	for _, n := range []string{"cover.jpg", "cover.jpeg", "cover.png",
		"folder.jpg", "folder.jpeg", "folder.png", "front.jpg", "front.png"} {
		p := filepath.Join(dir, n)
		if !cueAudioInsideDirWithPolicy(dir, p, policy) {
			continue
		}
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() && st.Size() > 0 {
			return p
		}
	}
	return ""
}

// OutputName 生成「01 - 歌名.flac」。曲号保留两位，排序与播放器习惯一致。
func OutputName(t Track) string {
	return OutputNameExt(t, ".flac")
}

// OutputNameExt 同 OutputName，但保留指定扩展名——多 FILE 的 cue 只补标签改名，
// 不能把 mp3 改成 flac。
func OutputNameExt(t Track, ext string) string {
	if ext == "" {
		ext = ".flac"
	}
	if !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	title := safeName(t.Title)
	if title == "" {
		return fmt.Sprintf("%02d%s", t.No, ext)
	}
	return fmt.Sprintf("%02d - %s%s", t.No, title, ext)
}

// safeName 只做文件名层面的清洗（不含目录分隔符），保留中文与空格。
// safeNameMaxBytes 是单段文件名的字节上限：255 字节是文件系统上限，
// 这里留出曲号前缀、扩展名和「 (2)」去重后缀的余量。
const safeNameMaxBytes = 180

// 整条输出路径的上限：单段文件名合规不代表整路径合规。
// Linux/POSIX PATH_MAX 通常为 4096 字节；Windows 传统 MAX_PATH 为 260
// 个 UTF-16 单元（未开启长路径时）。预留 48 字节/单元给隐藏中间态
// 「.<stem>.mldpart-<随机>」与备份后缀，避免最终名刚好合规但临时名超限。
const (
	splitPathMaxBytesUnix   = 4096
	splitPathMaxUnitsWin    = 260
	splitPathTempSuffixRoom = 48
)

// checkSplitTargetPathLen 在调用 ffmpeg 前拒绝整路径过长的目标，避免切到中途
// 才因 ENAMETOOLONG / MAX_PATH 失败留下半成品。
func checkSplitTargetPathLen(dst string, trackNo int) error {
	return checkSplitTargetPathLenFor(runtime.GOOS, dst, trackNo)
}

func checkSplitTargetPathLenFor(goos, dst string, trackNo int) error {
	length, limit := len(dst), splitPathMaxBytesUnix-splitPathTempSuffixRoom
	if goos == "windows" {
		length = len(utf16.Encode([]rune(dst)))
		limit = splitPathMaxUnitsWin - splitPathTempSuffixRoom
	}
	if length <= limit {
		return nil
	}
	base := filepath.Base(dst)
	return core.NewAppError("cue_target_path_too_long",
		fmt.Sprintf("第 %d 轨输出路径过长（当前 %d，上限 %d）：%s，请缩短输出目录或歌名",
			trackNo, length, limit, base),
		model.NoteParams{"track": trackNo, "length": length, "limit": limit, "file": base})
}

func safeName(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) {
			continue
		}
		switch r {
		case '\\', '/', ':', '*', '?', '"', '<', '>', '|':
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	s = strings.TrimSpace(b.String())
	s = strings.Trim(s, ".")
	// 去掉首尾点后可能重新露出空格（"歌名 ." → "歌名 "），要再收一次；
	// 截断点也可能落在空格/点上，同样清理，避免尾随空格被 SMB/Windows 裁掉。
	s = strings.TrimSpace(s)
	// 按 UTF-8 字节截断，不能按 rune 数：120 个汉字是 360 字节，再拼上
	// 「01 - 」前缀和「.flac」后缀就超过文件系统 255 字节上限（ENAMETOOLONG）。
	if len(s) > safeNameMaxBytes {
		cut := safeNameMaxBytes
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut]
	}
	s = strings.TrimRight(s, ". ")
	return s
}

func trimFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', 3, 64)
}
