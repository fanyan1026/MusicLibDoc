package fix

// 歌词文件类动作：孤儿歌词认领/改名/删除、内嵌元数据修正。
import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func ActAdoptLrc(track *model.Track, issue model.Issue, dryRun bool, logf ...LogFunc) (string, error) {
	if track == nil {
		return "", errors.New("缺少曲目记录，无法配对歌词")
	}
	guess := issueExtraString(issue, "guess_lrc", "")
	// 扫描把孤立歌词存进 db["orphans"]，从不写成曲目 issue，所以这里必须自己
	// 找回候选，否则「配对歌词」这个动作会一直失败。
	if guess == "" {
		guess = findOrphanLrcForTrack(track)
		if guess == "" {
			return "", errors.New("没有找到疑似同名的孤立歌词")
		}
	}
	if _, err := os.Stat(guess); err != nil {
		return "", errors.New("疑似歌词文件已不存在：" + filepath.Base(guess))
	}
	audioStem := strings.TrimSuffix(track.Path, filepath.Ext(track.Path))
	dest := audioStem + ".lrc"
	if err := requireMusicPath(guess, dest); err != nil {
		return "", err
	}
	if core.AbsEqual(dest, guess) {
		return "", ErrNoChange
	}
	if _, err := os.Stat(dest); err == nil {
		return "", errors.New("目标文件已存在：" + filepath.Base(dest))
	}
	if dryRun {
		return fmt.Sprintf("歌词改名 → %s（由 %s 配对）", filepath.Base(dest), filepath.Base(guess)), nil
	}
	// 改名走「锁 + 读回校验」；跨挂载点（孤儿歌词在别的盘）rename 会 EXDEV，
	// 此时退化成复制 + 校验 + 删源文件，不能直接失败。两条路径一起按序加锁。
	unlock := store.LockPaths(guess, dest)
	defer unlock()
	// 锁外检查到锁内之间有窗口：候选保存任务可能刚写到目标 .lrc，
	// 拿到同一把锁后必须再确认一次，不能直接 rename 覆盖。
	if _, statErr := os.Stat(dest); statErr == nil {
		return "", errors.New("目标文件已存在：" + filepath.Base(dest))
	}
	if err := moveFileVerified(guess, dest); err != nil {
		return "", err
	}
	if err := removeOrphanLrc(guess); err != nil {
		pickLogf(logf)("WARN", "清理孤立歌词记录失败（文件已配对："+filepath.Base(dest)+"）："+err.Error())
	}
	track.LrcPath = dest
	track.LrcName = filepath.Base(dest)
	stampEdited(track)
	return fmt.Sprintf("歌词改名 → %s（由 %s 配对）", filepath.Base(dest), filepath.Base(guess)), nil
}

// findOrphanLrcForTrack 在 db["orphans"]（扫描发现的孤立歌词）里挑一首候选：
// 只认同目录，且文件名（去扩展名）与音频同名或互相包含。
func findOrphanLrcForTrack(track *model.Track) string {
	if track == nil {
		return ""
	}
	audioPath := track.Path
	if audioPath == "" {
		return ""
	}
	dir := filepath.Dir(audioPath)
	stem := core.NormKey(strings.TrimSuffix(filepath.Base(audioPath), filepath.Ext(audioPath)))
	if stem == "" {
		return ""
	}
	// 音频文件名常带「NN - 」前缀，孤立歌词常常只有歌名；把标签标题也当作
	// 比对基准，否则「01 - 晴天.lrc」永远配不上「周杰伦 - 晴天.flac」。
	stems := []string{stem}
	if tt := core.NormKey(track.Title); tt != "" && tt != stem {
		stems = append(stems, tt)
	}
	best, bestScore := "", 0
	for _, p := range orphanLrcPaths() {
		if !core.AbsEqual(filepath.Dir(p), dir) {
			continue
		}
		cs := core.NormKey(strings.TrimSuffix(filepath.Base(p), filepath.Ext(p)))
		if cs == "" {
			continue
		}
		score := 0
		for _, s := range stems {
			switch {
			case cs == s:
				if 3 > score {
					score = 3
				}
			case len([]rune(cs)) >= 2 && len([]rune(s)) >= 2 &&
				(strings.Contains(cs, s) || strings.Contains(s, cs)):
				// 包含匹配要求两边都至少 2 个字：单字键（A、Love 的首字母）会命中
				// 目录里所有含该字的歌词，A.lrc 被配给 AB.flac、Love.lrc 被配给
				// Lover.flac，而且改名没有留底，配错了无法回溯。
				if 2 > score {
					score = 2
				}
			}
		}
		// 同分时取文件名更长的那个（更具体的候选），保证两次执行结果一致。
		if score > 0 && (score > bestScore || (score == bestScore && len(filepath.Base(p)) > len(filepath.Base(best)))) {
			best, bestScore = p, score
		}
	}
	if bestScore >= 2 {
		return best
	}
	return ""
}
func orphanLrcPaths() []string {
	var out []string
	store.DbRead(func(lib *model.Library) {
		out = append(out, lib.Orphans...)
	})
	return out
}

// removeOrphanLrc 从待配对列表里去掉一条已用掉的孤立歌词。
// 这里已经是「改名成功之后」的收尾，写失败不该让整个动作报错（文件确实搬了），
// 但也不能像以前那样静默丢掉，否则列表里一直挂着已经不存在的路径。
func removeOrphanLrc(p string) error {
	return store.DbChange(func(lib *model.Library, ch *store.Change) {
		if lib.Orphans == nil {
			return
		}
		keep := make([]string, 0, len(lib.Orphans))
		for _, s := range lib.Orphans {
			// 空条目不是歌词路径：留着会让待配对列表一直显示脏数据。
			if s == "" || core.AbsEqual(s, p) {
				continue
			}
			keep = append(keep, s)
		}
		ch.SetMeta("orphans", keep)
	})
}

// addOrphanLrc 把不再被任何曲目引用的歌词登记进 db["orphans"]，
// 避免「改用同名歌词」后旧文件在扫描前一直不出现在待配对列表里。
// 写入失败必须往上抛：这条登记就是这个动作的全部意义，丢了等于旧歌词人间蒸发。
func addOrphanLrc(p string) error {
	if p == "" {
		return nil
	}
	if _, err := os.Stat(p); err != nil {
		return nil
	}
	return store.DbChange(func(lib *model.Library, ch *store.Change) {
		for _, s := range lib.Orphans {
			if core.AbsEqual(s, p) {
				return
			}
		}
		// 新库/还没扫过的库没有 orphans 字段（Orphans == nil）同样走这里：
		// 「改用同名歌词」把曲目指到新文件后，旧歌词必须进入待配对列表，
		// 不能等下一次全量扫描才凭空冒出来。
		next := make([]string, len(lib.Orphans)+1)
		copy(next, lib.Orphans)
		next[len(lib.Orphans)] = p
		ch.SetMeta("orphans", next)
	})
}
func ActRenameLrc(track *model.Track, issue model.Issue, dryRun bool) (string, error) {
	// 目标路径统一由 PlanRenameAction 计算，保证规划与执行只此一套逻辑。
	pl, err := PlanRenameAction(track, "rename_lrc", issue)
	if err != nil {
		return "", err
	}
	p := pl.OldPath
	dest := pl.NewPath
	expected := filepath.Base(dest)
	if pl.Status == RenameSkip {
		return "", ErrNoChange
	}
	if pl.Kind == RenameKindAdopt {
		// 目标文件已存在时不再直接报错：同目录里可能已经有按规范命名的
		// 歌词（另一个版本/之前刮削留下的），直接改用即可，原文件保留不删除。
		return ActAdoptNamedLrc(track, model.Issue{Extra: map[string]any{"extra": map[string]any{"target_lrc": pl.AdoptPath}}}, dryRun)
	}
	if !dryRun {
		// 旧/新歌词路径一起按序加锁：避免改名途中另一路保存刚写到旧路径或新路径。
		unlock := store.LockPaths(p, dest)
		defer unlock()
		if _, statErr := os.Stat(dest); statErr == nil {
			return "", errors.New("目标歌词文件已存在：" + filepath.Base(dest))
		}
		if err := moveFileVerified(p, dest); err != nil {
			return "", err
		}
		if SidecarMoved != nil {
			SidecarMoved(p, dest)
		}
		track.LrcPath = dest
		track.LrcName = filepath.Base(dest)
		stampEdited(track)
	}
	return fmt.Sprintf("歌词改名 → %s（由 %s 改名）", expected, filepath.Base(p)), nil
}

// ActAdoptNamedLrc 把曲目指向同目录里已存在的规范命名歌词，不移动、不覆盖任何文件。
// 用于“文件名不符”但目标 .lrc 已经存在的情况：此时再做 os.Rename 只会撞名失败。
func ActAdoptNamedLrc(track *model.Track, issue model.Issue, dryRun bool) (string, error) {
	if track == nil {
		return "", errors.New("缺少曲目记录，无法改用歌词")
	}
	target := issueExtraString(issue, "target_lrc", "")
	if target == "" {
		return "", errors.New("没有找到可改用的规范歌词")
	}
	if err := adoptableLrcError(target, track.ID, "规范歌词已不存在："); err != nil {
		return "", err
	}
	if err := requireMusicPath(target); err != nil {
		return "", err
	}
	if !dryRun {
		// 旧歌词不再被本曲目引用：登记为孤立歌词，页面统计与「歌词待配对」
		// 列表在下次扫描前就保持一致（扫描后会按实际磁盘重算）。
		if old := track.LrcPath; old != "" && !core.AbsEqual(old, target) {
			if err := addOrphanLrc(old); err != nil {
				return "", err
			}
		}
		track.LrcPath = target
		track.LrcName = filepath.Base(target)
		stampEdited(track)
	}
	return fmt.Sprintf("改用同名歌词「%s」（原文件保留）", filepath.Base(target)), nil
}
func lrcMetaValue(track *model.Track, rawKey, fallbackKey string) string {
	// 新扫描记录会带 tag_* 原始音频标签；显式存在但为空时不再回落到
	// 文件名/目录兜底值，避免把文件名当元数据写进 LRC 抬头。
	switch rawKey {
	case "tag_title":
		if track.HasTagTitle() {
			return strings.TrimSpace(track.TagTitle)
		}
	case "tag_artist":
		if track.HasTagArtist() {
			return strings.TrimSpace(track.TagArtist)
		}
	case "tag_album":
		if track.HasTagAlbum() {
			return strings.TrimSpace(track.TagAlbum)
		}
	}
	switch fallbackKey {
	case "title":
		return strings.TrimSpace(track.Title)
	case "artist":
		return strings.TrimSpace(track.Artist)
	case "album":
		return strings.TrimSpace(track.Album)
	}
	return ""
}
func ActFixLrcMeta(track *model.Track, issue model.Issue, dryRun bool, logf ...LogFunc) (string, error) {
	if track == nil {
		return "", errors.New("缺少曲目记录，无法修正歌词抬头")
	}
	p := track.LrcPath
	// lrc_path 可能被历史数据写坏；改写前必须确认目标仍在音乐目录内，
	// 否则这里会去改写音乐目录外的任意文本文件（同类动作与终处理已有此校验）。
	if err := requireMusicPath(p); err != nil {
		return "", err
	}
	if !dryRun {
		unlock := store.LockPath(p)
		defer unlock()
	}
	text, _, err := ReadLrcText(p)
	if err != nil {
		return "", err
	}
	text = core.NormalizeText(text)
	parsed := core.ParseText(text)
	existing := map[string]string{
		"ti": strings.TrimSpace(parsed.Meta["ti"]),
		"ar": strings.TrimSpace(parsed.Meta["ar"]),
		"al": strings.TrimSpace(parsed.Meta["al"]),
	}
	want := map[string]string{
		"ti": lrcMetaValue(track, "tag_title", "title"),
		"ar": lrcMetaValue(track, "tag_artist", "artist"),
		"al": lrcMetaValue(track, "tag_album", "album"),
	}

	var headLines, body []string
	normalized := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	for _, ln := range strings.Split(normalized, "\n") {
		t := strings.TrimSpace(ln)
		if m := core.MetaTagRe.FindStringSubmatch(t); m != nil {
			k := strings.ToLower(m[1])
			if k == "ti" || k == "ar" || k == "al" {
				continue
			}
			if len(body) == 0 {
				headLines = append(headLines, ln)
				continue
			}
		}
		body = append(body, ln)
	}

	final := map[string]string{}
	var newHead []string
	// 抬头只认真来源：音频标签（want，来自 tag_*）优先，其次保留歌词已有抬头。
	// 三者都没有就留空、返回 ErrNoChange 计入 skipped —— 绝不用文件名/目录名猜。
	// track["title"] 是 titleFromStem 从文件名猜的（IMG_1234、Track 01 都可能），
	// track["album"]/["artist"] 无标签时是原始文件夹名，写进 LRC 抬头等于制造
	// 错误元数据，而很多播放器把 LRC 抬头当权威信息。真正缺元数据的曲目应走
	// 手动匹配 / 下载歌词流程拿到平台数据，而不是往歌词里塞一个猜出来的值。
	for _, k := range []string{"ti", "ar", "al"} {
		v := want[k]
		if v == "" {
			// 音频标签为空时保留原有抬头，不拿空值把已有信息删掉。
			v = existing[k]
		}
		// LRC 抬头是方括号字段，标签里的 ] 或换行会截断/注入新行。
		v = strings.TrimSpace(core.CleanMeta(v))
		final[k] = v
		if v != "" {
			newHead = append(newHead, "["+k+":"+v+"]")
		}
	}
	out := strings.TrimSpace(strings.Join(append(append(headLines, newHead...), body...), "\n")) + "\n"
	if strings.TrimSpace(out) == strings.TrimSpace(text) {
		return "", ErrNoChange
	}
	if dryRun {
		return fmt.Sprintf("预检：将同步 LRC 抬头：ti=%s ar=%s al=%s（未写入）", final["ti"], final["ar"], final["al"]), nil
	}
	if err := WriteTextWithBackupLocked(p, out, logf...); err != nil {
		return "", err
	}
	return fmt.Sprintf("已同步 LRC 抬头：ti=%s ar=%s al=%s", final["ti"], final["ar"], final["al"]), nil
}
