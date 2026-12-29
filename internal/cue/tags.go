package cue

// 多 FILE 的 cue（一轨一个文件）不需要分割：文件已经是分好的。
// 这里做的是「按 cue 的元数据补标签 + 按曲号歌名改名」，然后文件留在原地，
// 由「预览整理」按标签算路径入库——cue 只当一份更可信的元数据表。

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"github.com/fanyan1026/MusicLibDoc/internal/tagio"
)

// renameAudioNoReplace 是测试可替换的改名入口；生产默认走 no-replace 原语。
var renameAudioNoReplace = atomicfs.RenameNoReplace

// TagResult 是一轨补标签/改名的结果。
type TagResult struct {
	No    int
	Old   string // 原文件路径
	New   string // 改名后的路径（没改名就是原路径）
	Title string
	Err   string
	// Note 是成功时的提示：如目标格式不支持部分字段时的跳过说明。
	Note string
}

// TagOptions 控制补标签的行为。
type TagOptions struct {
	// Progress 每处理完一轨回调一次（从 1 开始计数）。
	Progress func(i, total int, msg string)
	// Cancelled 每轨开始前调用；返回 true 时立即停止，不再写标签/改名。
	// 没有它的时候界面显示「已取消」，磁盘却已经被改完。
	Cancelled func() bool
}

// TagAndRename 按 cue 给每个文件写标签并改名，返回逐轨结果。
//
// 不改扩展名（mp3 还是 mp3），不转码，不移动目录。单轨失败不影响其它轨，
// 失败原因写进 TagResult.Err 让前端逐行显示。
func TagAndRename(sh *Sheet, baseDir string, opt TagOptions) ([]TagResult, error) {
	if sh == nil || len(sh.Tracks) == 0 {
		return nil, errors.New("cue 里没有 TRACK")
	}
	groups := sh.Groups
	if len(groups) == 0 {
		groups = []Group{{File: sh.File, Start: 0, Count: len(sh.Tracks)}}
	}
	res := make([]TagResult, 0, len(sh.Tracks))
	for _, g := range groups {
		if g.Count > 1 {
			var cancelled bool
			res, cancelled = appendWholeCueFailures(sh, g, baseDir, opt, res)
			if cancelled {
				return res, ErrCancelled
			}
			continue
		}
		audio := resolveAudio(baseDir, g.File)
		ambiguous := false
		if audio == "" && g.Count == 1 && g.Start < len(sh.Tracks) {
			// 重跑一次时 cue 里还是旧文件名（上一轮已经改过名），
			// 按「曲号 - 歌名」把它找回来，避免第二次补标签全军覆没。
			// 只按曲号认领会把标签写到同目录另一张专辑的文件上，所以还要
			// 比对文件名里的歌名；出现多个候选就拒绝，绝不猜。
			audio, ambiguous = findByTrackNo(baseDir, sh.Tracks[g.Start].No, sh.Tracks[g.Start].Title)
		}
		if audio == "" && len(sh.Tracks) == 1 {
			if ambiguous {
				return res, fmt.Errorf("目录里有多个「%02d - 」候选音频，无法确定对应文件；请先修正 cue 里的 FILE 名", sh.Tracks[g.Start].No)
			}
			return res, fmt.Errorf("找不到 cue 里写的音频文件：%s", g.File)
		}
		for i := g.Start; i < g.Start+g.Count && i < len(sh.Tracks); i++ {
			if opt.Cancelled != nil && opt.Cancelled() {
				return res, ErrCancelled
			}
			t := sh.Tracks[i]
			r := TagResult{No: t.No, Title: t.Title}
			if audio == "" {
				r.Old = filepath.Join(baseDir, g.File)
				r.New = r.Old
				r.Err = "找不到这一轨对应的音频文件：" + g.File
				if ambiguous {
					r.Err = fmt.Sprintf("目录里有多个「%02d - 」候选音频，无法确定对应文件；请先修正 cue 里的 FILE 名", t.No)
				}
				res = append(res, r)
				if opt.Progress != nil {
					opt.Progress(len(res), len(sh.Tracks), fmt.Sprintf("第 %d 轨缺文件", t.No))
				}
				continue
			}
			r.Old = audio
			r.New = audio
			updates, skipped := filterTagUpdates(filepath.Ext(audio), trackTagUpdates(sh, t))
			if err := media.WriteAudioTags(audio, updates, nil, false); err != nil {
				r.Err = "写标签失败：" + err.Error()
			} else {
				if len(skipped) > 0 {
					r.Note = "目标格式不支持写入部分字段，已跳过：" + strings.Join(skipped, ", ")
				}
				r.New = renameTo(audio, t)
				if r.New != audio {
					if err := renameAudioNoReplace(audio, r.New); err != nil {
						r.New = audio
						if errors.Is(err, os.ErrExist) {
							r.Err = "目标文件已存在，未覆盖"
						} else {
							r.Err = "改名失败：" + err.Error()
						}
					}
				}
			}
			// 改名后后续轨（理论上不会出现，组内只有一轨）也要指向新路径。
			audio = r.New
			res = append(res, r)
			if opt.Progress != nil {
				opt.Progress(len(res), len(sh.Tracks), filepath.Base(r.New))
			}
		}
	}
	return res, nil
}

// appendWholeCueFailures 处理「一个 FILE 挂多轨」的整轨写法：不能补标签，
// 逐轨返回失败并推进 Progress；返回是否被取消。
func appendWholeCueFailures(sh *Sheet, g Group, baseDir string, opt TagOptions, res []TagResult) ([]TagResult, bool) {
	for i := g.Start; i < g.Start+g.Count && i < len(sh.Tracks); i++ {
		if opt.Cancelled != nil && opt.Cancelled() {
			return res, true
		}
		t := sh.Tracks[i]
		res = append(res, TagResult{No: t.No, Title: t.Title,
			Old: filepath.Join(baseDir, g.File), New: filepath.Join(baseDir, g.File),
			Err: "这条 cue 的一个 FILE 下挂了多轨（整轨写法），请先分割再补标签"})
		// 逐轨上报失败也要推进进度，否则任务停在 0/N 直到结束。
		if opt.Progress != nil {
			opt.Progress(len(res), len(sh.Tracks), fmt.Sprintf("第 %d 轨：整轨 cue 需先分割", t.No))
		}
	}
	return res, false
}

// trackTagUpdates 把 cue 的元数据摊成标签更新表。
// 用 media 认的小写键：year / track / albumartist 会被内部归一化。
func trackTagUpdates(sh *Sheet, t Track) map[string]string {
	u := map[string]string{}
	if v := strings.TrimSpace(t.Title); v != "" {
		u["title"] = v
	}
	artist := strings.TrimSpace(t.Artist)
	if artist == "" {
		artist = strings.TrimSpace(sh.Artist)
	}
	if artist != "" {
		u["artist"] = artist
	}
	// albumartist 是专辑级字段：有专辑歌手就用它，没有才退回曲目歌手。
	albumArtist := strings.TrimSpace(sh.Artist)
	if albumArtist == "" {
		albumArtist = artist
	}
	if albumArtist != "" {
		u["albumartist"] = albumArtist
	}
	if v := strings.TrimSpace(sh.Album); v != "" {
		u["album"] = v
	}
	if v := cueYear(sh.Date); v != "" {
		u["year"] = v
	}
	if v := strings.TrimSpace(sh.Genre); v != "" {
		u["genre"] = v
	}
	u["track"] = strconv.Itoa(t.No)
	if n := len(sh.Tracks); n > 0 {
		u["tracktotal"] = strconv.Itoa(n)
	}
	return u
}

// cueYear 从 CUE 的 REM DATE 里取四位年份：日期常写 2004-05-06 或 2004/05/06，
// 而写标签只接受整数年份，原样传过去会让整首歌补标签/改名失败。
// 找不到完整四位数字时返回空串，调用方直接不写 year 字段。
func cueYear(v string) string {
	digits := make([]byte, 0, 4)
	for _, r := range strings.TrimSpace(v) {
		if r >= '0' && r <= '9' {
			digits = append(digits, byte(r))
			if len(digits) == 4 {
				return string(digits)
			}
			continue
		}
		if len(digits) > 0 {
			return ""
		}
	}
	return ""
}

// filterTagUpdates 按目标格式的能力表裁剪标签更新表：格式不支持写入的字段
// （如 DFF 只支持标题/歌手、不支持自定义标签）直接跳过，避免整首写标签失败。
// 返回裁剪后的更新表与按字典序排列的跳过字段名；格式本身不可写时不裁剪，
// 交由 media.WriteAudioTags 返回「不支持写入该格式」。
func filterTagUpdates(ext string, updates map[string]string) (map[string]string, []string) {
	caps := tagio.CapsFor(ext)
	if !caps.Write {
		return updates, nil
	}
	out := make(map[string]string, len(updates))
	var skipped []string
	for k, v := range updates {
		field := tagio.Field(k)
		if tagio.IsKnownField(field) {
			if !caps.CanWrite(field) {
				skipped = append(skipped, k)
				continue
			}
		} else if !caps.CustomTags {
			skipped = append(skipped, k)
			continue
		}
		out[k] = v
	}
	sort.Strings(skipped)
	return out, skipped
}

// isAudioNameExt 判断补标签/改名时是否当作音频。主名单从能力表的可写
// 格式派生；wv/tta 是 CUE 场景额外支持、但不在扫描准入里的两种容器。
func isAudioNameExt(ext string) bool {
	ext = strings.ToLower(ext)
	return ext == ".wv" || ext == ".tta" || tagio.CapsFor(ext).Write
}

// findByTrackNo 在目录里找上一轮改名生成的「NN - 歌名.ext」。
//
// 只按曲号前缀认领是危险的：同目录里另一张专辑/另一个来源也可能有
// 「01 - xxx.flac」。所以还必须比对歌名（renameTo 用的正是这首歌名），
// 有多个候选或歌名对不上时返回 ambiguous=true，由调用方报错让用户修 cue，
// 绝不写到无关文件上。
func findByTrackNo(dir string, no int, title string) (string, bool) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return "", false
	}
	prefix := fmt.Sprintf("%02d - ", no)
	title = strings.TrimSpace(safeName(title))
	policy := store.NewRootPolicy([]string{dir})
	var matched []string
	var prefixed []string
	for _, e := range ents {
		if e.IsDir() || !isAudioNameExt(filepath.Ext(e.Name())) {
			continue
		}
		if !cueAudioInsideDirWithPolicy(dir, filepath.Join(dir, e.Name()), policy) {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		prefixed = append(prefixed, name)
		if title == "" {
			continue
		}
		rest := strings.TrimSuffix(name[len(prefix):], filepath.Ext(name))
		if strings.EqualFold(strings.TrimSpace(rest), title) {
			matched = append(matched, name)
		}
	}
	if len(matched) == 1 {
		return filepath.Join(dir, matched[0]), false
	}
	if len(matched) > 1 {
		return "", true
	}
	if title == "" && len(prefixed) == 1 {
		// cue 没写 TITLE，目录里又只有一个该曲号的文件，才敢认。
		return filepath.Join(dir, prefixed[0]), false
	}
	if len(prefixed) > 0 {
		return "", true
	}
	return "", false
}

// renameTo 算改名后的路径：同目录 + 「01 - 歌名」+ 原扩展名。
// 目标已存在且不是自己时保持原名，避免覆盖别人的文件。
func renameTo(path string, t Track) string {
	dir := filepath.Dir(path)
	dst := filepath.Join(dir, OutputNameExt(t, filepath.Ext(path)))
	if dst == path {
		return path
	}
	if _, err := os.Lstat(dst); err == nil {
		return path
	}
	return dst
}
