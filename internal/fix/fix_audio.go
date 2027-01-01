// Package fix 实现曲目标签、歌词、封面等修复动作与人工标记。
package fix

// 音频类动作：覆盖歌词、改名音频、写标签、内嵌歌词写入与导出。
import (
	"context"
	"errors"
	"fmt"
	"github.com/fanyan1026/MusicLibDoc/internal/naming"
	"os"
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/match"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func SaveLyricWithOptions(track *model.Track, text string, dryRun bool, opt core.LyricWriteOptions, logf ...LogFunc) (string, int, error) {
	if track == nil {
		return "", 0, errors.New("缺少曲目记录，无法保存歌词")
	}
	text = core.FinalizeLyricText(track.Meta(), text, opt)
	if !core.HasEffectiveLyricText(text) {
		return "", 0, errors.New("候选歌词没有时间轴或有效歌词正文，已拒绝写入")
	}
	target := track.LrcPath
	audioPath := track.Path
	if target == "" {
		stem := strings.TrimSuffix(filepath.Base(audioPath), filepath.Ext(audioPath))
		target = filepath.Join(filepath.Dir(audioPath), stem+".lrc")
	}
	policy := store.LoadRootPolicy()
	if !policy.CheckLoose(target).Allow || !policy.CheckLoose(audioPath).Allow {
		return "", 0, errors.New("歌词目标路径不在音乐目录内，已拒绝写入")
	}
	if !dryRun {
		// 候选保存、自动下载与手动修复可能同时写同一个 .lrc；统一按目标路径
		// 加锁，避免两个写入方 last-wins 把已校对的歌词覆盖掉。
		unlock := store.LockPath(target)
		defer unlock()
		// 覆盖已有 .lrc 前先留一份 .bak：用户手写的翻译/校对/offset 一旦被
		// 自动补轴或整批重下覆盖就找不回来了，而自动补轴是无人值守路径。
		if err := WriteTextWithBackupLocked(target, text, logf...); err != nil {
			return "", 0, err
		}
		// 记录歌词写入时间，扫描合并据此判断当前库里的路径/签名比扫描快照新。
		stampEdited(track)
	}
	return target, len(core.ParseText(text).Entries), nil
}
func ActReplaceLyric(ctx context.Context, track *model.Track, issue model.Issue, dryRun bool, opt core.LyricWriteOptions, logf ...LogFunc) (string, error) {
	if track == nil {
		return "", errors.New("缺少曲目记录，无法替换歌词")
	}
	cfg := store.LoadConfigSnapshot()
	rt := provider.NewRuntime(cfg).WithContext(ctx)
	pr := match.ChooseForTrack(*track, rt, nil)
	if err := checkReplaceLyricPick(pr, cfg.MinMatchScore); err != nil {
		return "", err
	}
	path, lines, err := SaveLyricWithOptions(track, pr.Text, dryRun, opt, logf...)
	if err != nil {
		return "", err
	}
	if !dryRun {
		track.LrcPath = path
		track.LrcName = filepath.Base(path)
	}
	return fmt.Sprintf("重新下载歌词 → %s（评分 %.0f，%s，%d 行）", pr.Cand.Source, pr.Score, pr.How, lines), nil
}

// checkReplaceLyricPick 区分「平台取歌词失败（可重试）」与「平台确实没有
// 匹配歌词」；PickResult.Err 携带网络/风控错误时必须原样上抛，不能提示成
// 没有找到匹配度足够的歌词。
func checkReplaceLyricPick(pr *match.PickResult, minScore int) error {
	if pr != nil && pr.Err != nil {
		return fmt.Errorf("平台取歌词失败（网络或风控），可重试：%w", pr.Err)
	}
	if pr == nil || strings.TrimSpace(pr.Text) == "" {
		return fmt.Errorf("平台没找到匹配度 ≥%d 的歌词", minScore)
	}
	return nil
}
func ActRenameAudio(track *model.Track, issue model.Issue, dryRun bool) (string, error) {
	// 目标路径、歌词联动与撞名判断全部来自 PlanRenameAction，规划与执行同源。
	pl, err := PlanRenameAction(track, "rename_audio", issue)
	if err != nil {
		return "", err
	}
	if pl.Status == RenameSkip {
		return "", ErrNoChange
	}
	if pl.Status == RenameConflict {
		return "", errors.New(pl.Reason)
	}
	p := pl.OldPath
	dest := pl.NewPath
	expected := filepath.Base(dest)
	curLrc := pl.OldLrc
	newLrc := pl.NewLrc
	moveLrc := pl.MoveLrc
	adoptLrc := pl.AdoptLrc
	if adoptLrc {
		// 计划可能已经过期（期间别的曲目改用了这份歌词，或目标被换成目录/软链）：
		// 执行前再查一次，避免两首歌共用一份 .lrc 或把目录登记成 lrc_path。
		if err := adoptableLrcError(newLrc, track.ID, "目标歌词已不存在："); err != nil {
			return "", err
		}
	}
	if dryRun {
		return "音频重命名 → " + expected + renameSuffix(moveLrc, adoptLrc), nil
	}
	// 改名同时涉及旧/新音频路径与随行歌词路径：全部按序加锁。
	// 与 WriteAudioTagsWithCover、SaveLyricWithOptions 等单路径写入共用同一套
	// 归一化锁键，避免改名期间对方把旧文件名重新写回来，或歌词移动撞上保存。
	lockPaths := []string{p, dest}
	if moveLrc || adoptLrc {
		lockPaths = append(lockPaths, curLrc, newLrc)
	}
	unlock := store.LockPaths(lockPaths...)
	defer unlock()
	if adoptLrc {
		// 锁内再校验一次目标歌词：规划到加锁之间可能被别的操作替换或登记给其他曲目。
		if err := adoptableLrcError(newLrc, track.ID, "目标歌词已不存在："); err != nil {
			return "", err
		}
	}
	if err := atomicfs.RenameNoReplace(p, dest); err != nil {
		return "", err
	}
	if moveLrc {
		if err := moveLyricForRename(curLrc, newLrc); err != nil {
			return "", rollbackAudioRename(p, dest, err, "歌词同步改名失败")
		}
	}
	if adoptLrc && curLrc != "" && !core.AbsEqual(curLrc, newLrc) {
		// 改用同名歌词后旧歌词不再被曲目引用，必须登记为孤立歌词；失败时
		// 回滚音频改名，避免账本/曲库与磁盘状态不一致。
		if err := addOrphanLrc(curLrc); err != nil {
			return "", rollbackAudioRename(p, dest, err, "登记旧歌词失败")
		}
	}
	if moveLrc || adoptLrc {
		track.LrcPath = newLrc
		track.LrcName = filepath.Base(newLrc)
		stampEdited(track)
	}
	oldID := track.ID
	track.SetPrevID(oldID)
	track.Path = dest
	track.Name = filepath.Base(dest)
	// 曲目主键 = 路径哈希，必须一起换：只改 path 不改 id，下一次增量扫描会
	// 按新路径生成新记录、把旧 id 当删除，人工标记/核对结论/歌词路径全部丢失；
	// 与扫描并发时还会同一路径两条记录（重复展示、重复批量处理）。
	track.ID = naming.TrackID(dest)
	stampEdited(track)
	// 路径变了，任何按旧路径索引的记录（入库账本）都要跟着改，
	// 否则撤销会指向一个已经不存在的文件。
	if PathMoved != nil {
		PathMoved(p, dest)
	}
	return "音频重命名 → " + expected + renameSuffix(moveLrc, adoptLrc), nil
}

// moveLyricForRename 在音频改名成功后同步改歌词：目标已存在时绝不覆盖对方歌词，
// 失败由调用方回滚音频，保持磁盘与曲库的 lrc_path 一致。
// 调用方必须已用 store.LockPaths 持有 curLrc 与 newLrc 的锁，不能在这里再次加锁。
func moveLyricForRename(curLrc, newLrc string) error {
	if newLrc != curLrc {
		if _, statErr := os.Stat(newLrc); statErr == nil {
			return errors.New("目标歌词文件已存在（可能刚被写入），未覆盖对方歌词")
		}
	}
	if err := atomicfs.RenameNoReplace(curLrc, newLrc); err != nil {
		return fmt.Errorf("歌词改名失败：%v", err)
	}
	if SidecarMoved != nil {
		SidecarMoved(curLrc, newLrc)
	}
	return nil
}

// rollbackAudioRename 把已改名的音频搬回旧路径；路径锁由调用方 defer 释放。
func rollbackAudioRename(p, dest string, cause error, action string) error {
	if rbErr := atomicfs.RenameNoReplace(dest, p); rbErr != nil {
		return fmt.Errorf("%s（%v），音频改名回滚失败（%v），请手动检查", action, cause, rbErr)
	}
	return fmt.Errorf("%s，已回滚音频：%v", action, cause)
}

func renameSuffix(moveLrc, adoptLrc bool) string {
	if moveLrc {
		return "（歌词同步改名）"
	}
	if adoptLrc {
		return "（已改用同名歌词）"
	}
	return ""
}
func ActFixTags(track *model.Track, issue model.Issue, dryRun bool) (string, error) {
	if track == nil {
		return "", errors.New("缺少曲目记录，无法修正标签")
	}
	extra := issueExtraMap(issue)
	field := core.Str(extra["field"])
	if field != "artist" && field != "album" {
		return "", errors.New("缺少可写入的标签字段")
	}
	if !track.TagWritable {
		return "", fmt.Errorf("当前格式（%s）暂不支持写标签", filepath.Ext(track.Name))
	}
	// 真实标签只认平台刮削/手动选版本得到的专辑元数据，绝不用文件夹名覆盖。
	// 文件夹名只是用户整理目录时起的名字，未必等于官方歌手/专辑名。
	albumID := core.Str(extra["album_id"])
	if albumID == "" {
		albumID = track.AlbumID
	}
	meta := match.AlbumMetaFor(store.LoadAlbumMeta(), albumID)
	expected := ""
	if field == "artist" {
		expected = strings.TrimSpace(meta.Artist)
	} else {
		expected = strings.TrimSpace(meta.Name)
	}
	if expected == "" {
		return "", errors.New("这张专辑还没有平台刮削的真实标签，请先点「刮削标签与封面」或手动选择专辑版本")
	}
	cur := core.Str(extra["current"])
	if cur == "" {
		if field == "artist" {
			cur = track.Artist
		} else {
			cur = track.Album
		}
	}
	if dryRun {
		return fmt.Sprintf("预检：将按平台真实标签把 %s「%s」→「%s」", field, cur, expected), nil
	}
	if err := requireMusicPath(track.Path); err != nil {
		return "", err
	}
	if cur == expected {
		return "", ErrNoChange
	}
	updates := map[string]string{field: expected}
	if err := media.WriteAudioTags(track.Path, updates, nil, false); err != nil {
		return "", err
	}
	intake.TouchDst(track.Path)
	return fmt.Sprintf("%s 按平台真实标签 → %s", field, expected), nil
}
func inlineCapable(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".flac" || ext == ".mp3" || ext == ".wav" || ext == ".ape" || ext == ".dsf"
}
func ActWriteInline(track *model.Track, issue model.Issue, dryRun bool) (string, error) {
	if track == nil {
		return "", errors.New("缺少曲目记录，无法写入内嵌歌词")
	}
	p := track.Path
	lp := track.LrcPath
	if st, err := os.Stat(lp); err != nil || st.IsDir() {
		return "", errors.New("没有可写回的外挂 .lrc")
	}
	if err := requireMusicPath(p, lp); err != nil {
		return "", err
	}
	if !inlineCapable(p) {
		return "", fmt.Errorf("当前格式（%s）暂不支持写内嵌歌词，可用「导出内嵌歌词为 .lrc」反向同步", strings.ToLower(filepath.Ext(p)))
	}
	text, _, err := ReadLrcText(lp)
	if err != nil {
		return "", err
	}
	text = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")) + "\n"
	overwrite := issueOverwrite(issue)
	if !dryRun && !overwrite {
		return "", errors.New("写入内嵌会替换音频里现有的歌词：需要先确认（overwrite）")
	}
	if dryRun {
		return fmt.Sprintf("预检：将把 %s 的 %d 行歌词写成唯一的 LYRICS（同时清掉其它含 LYRIC 的字段）",
			filepath.Base(lp), strings.Count(text, "\n")), nil
	}
	lyricText := text
	if err := media.WriteAudioTags(p, nil, &lyricText, true); err != nil {
		return "", err
	}
	intake.TouchDst(p)
	stampEdited(track)
	return fmt.Sprintf("内嵌歌词已统一为一份 LYRICS（%d 行，其它歌词字段已清掉）", strings.Count(text, "\n")), nil
}
func ActExportInline(track *model.Track, issue model.Issue, dryRun bool, logf ...LogFunc) (string, error) {
	if track == nil {
		return "", errors.New("缺少曲目记录，无法导出内嵌歌词")
	}
	p := track.Path
	if err := requireMusicPath(p); err != nil {
		return "", err
	}
	audio, err := media.ReadAudio(p)
	if err != nil || len(audio.Lyrics) == 0 {
		return "", errors.New("音频里没有内嵌歌词")
	}
	inline := audio.Lyrics[0]
	text := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(inline.Text, "\r\n", "\n"), "\r", "\n")) + "\n"
	dest := filepath.Join(filepath.Dir(p), strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))+".lrc")
	if err := requireMusicPath(dest); err != nil {
		return "", err
	}
	exists := false
	if _, err := os.Stat(dest); err == nil {
		exists = true
	}
	overwrite := issueOverwrite(issue)
	if exists && !overwrite {
		return "", errors.New("同名 .lrc 已存在：需要勾选确认覆盖（覆盖前会留底并读回校验，失败自动还原）")
	}
	if dryRun {
		suffix := ""
		if exists {
			suffix = "（覆盖已有文件）"
		}
		return fmt.Sprintf("预检：将从内嵌（%s）导出 %d 行到 %s%s", inline.Key,
			strings.Count(text, "\n"), filepath.Base(dest), suffix), nil
	}
	if err := WriteTextLocked(dest, text, logf...); err != nil {
		return "", err
	}
	track.LrcPath = dest
	track.LrcName = filepath.Base(dest)
	stampEdited(track)
	suffix := ""
	if exists {
		suffix = "，已覆盖原文件"
	}
	return fmt.Sprintf("已导出内嵌歌词 → %s（%d 行%s）", filepath.Base(dest), strings.Count(text, "\n"), suffix), nil
}
