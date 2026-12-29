package fix

// 改名目标计算：只算「现路径 → 新路径」与撞名情况，不写盘、不改曲目。
// 执行侧（ActRenameLrc / ActRenameAudio）统一走这里拿目标名，
// 保证「算出来的名字」和「真正写下的名字」只有一套逻辑。
// 重命名预览界面已下线，这里只剩执行所需的规划逻辑。

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 规划结果的 kind 取值。
const (
	RenameKindAudio = "audio"
	RenameKindLrc   = "lrc"
	RenameKindAdopt = "adopt"
)

// 规划结果的 status 取值。
const (
	RenamePlan     = "plan"     // 可执行
	RenameSkip     = "skip"     // 已经是目标名，无需改名
	RenameConflict = "conflict" // 目标已存在，执行会失败
	RenameError    = "error"    // 无法规划或路径越界
)

// PlanRenameAction 计算某个改名动作的目标路径。
// 返回值字段：id/name/kind/action/old_path/new_path/old_lrc/new_lrc/
// move_lrc/adopt_lrc/adopt_path/status/reason。
func PlanRenameAction(track map[string]any, action string, issue map[string]any) (map[string]any, error) {
	out := map[string]any{
		"id": core.Str(track["id"]), "name": core.Str(track["name"]),
		"action": action, "status": RenamePlan,
	}
	var err error
	switch action {
	case "adopt_named_lrc":
		err = planAdoptNamedLrc(out, track, issue)
	case "rename_lrc":
		err = planRenameLrc(out, track)
	case "rename_audio":
		err = planRenameAudio(out, track)
	default:
		return nil, errors.New("不支持的重命名动作：" + action)
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// planAdoptNamedLrc 扫描已确认同目录存在规范歌词：不改名任何文件，只把曲目指过去。
func planAdoptNamedLrc(out map[string]any, track, issue map[string]any) error {
	target := core.Str(scan.GetExtra(issue)["target_lrc"])
	if target == "" {
		return errors.New("没有找到可改用的规范歌词")
	}
	if err := adoptableLrcError(target, core.Str(track["id"]), "规范歌词已不存在："); err != nil {
		return err
	}
	if err := requireMusicPath(target); err != nil {
		return err
	}
	out["kind"] = RenameKindAdopt
	out["old_path"] = core.Str(track["lrc_path"])
	out["new_path"] = core.Str(track["lrc_path"])
	out["adopt_path"] = target
	out["reason"] = "同目录已有同名歌词，将直接改用（原歌词保留）"
	return nil
}

// adoptableLrcError 校验「直接把曲目指向已有 .lrc」的目标：必须存在且是普通
// 文件（Lstat 不跟随软链，目录/软链一律拒绝），并且没有被曲库里另一首曲目
// 登记——否则两首歌会共用一份 .lrc，之后给任一首修歌词都会整份改写另一首。
func adoptableLrcError(target, selfID, missing string) error {
	fi, err := os.Lstat(target)
	if err != nil {
		return errors.New(missing + filepath.Base(target))
	}
	if !fi.Mode().IsRegular() {
		return errors.New("目标歌词路径不是普通文件，无法改用同名歌词：" + filepath.Base(target))
	}
	if lrcOwnedByOther(target, selfID) {
		return errors.New("目标歌词已被其他曲目使用，已拒绝改用（会两首共用一份歌词）")
	}
	return nil
}

// planRenameLrc 歌词只跟随音频主文件名，不按标签生成目标名。
func planRenameLrc(out map[string]any, track map[string]any) error {
	p := core.Str(track["lrc_path"])
	audio := core.Str(track["path"])
	if p == "" || audio == "" {
		return errors.New("缺少音频或歌词路径，无法计算目标文件名")
	}
	expected := strings.TrimSuffix(filepath.Base(audio), filepath.Ext(audio)) + ".lrc"
	dest := filepath.Join(filepath.Dir(p), expected)
	out["kind"] = RenameKindLrc
	out["old_path"] = p
	out["new_path"] = dest
	if core.AbsEqual(dest, p) {
		out["status"] = RenameSkip
		out["reason"] = "文件名已符合规范"
		return nil
	}
	if err := requireMusicPath(p, audio, dest); err != nil {
		return err
	}
	if _, err := os.Lstat(dest); err == nil {
		// 与执行侧一致：目标已存在时改用，不新建也不覆盖；但目录/软链或已被
		// 其他曲目占用的 .lrc 不能直接登记。
		if err := adoptableLrcError(dest, core.Str(track["id"]), "目标歌词已不存在："); err != nil {
			return err
		}
		out["kind"] = RenameKindAdopt
		out["new_path"] = p
		out["adopt_path"] = dest
		out["reason"] = "同目录已有同名歌词，将直接改用（原歌词保留）"
	}
	return nil
}

// planRenameAudio 重命名音频；目标已存在时规划阶段就标冲突（执行侧会中止）。
func planRenameAudio(out map[string]any, track map[string]any) error {
	if !store.LoadConfigSnapshot().RenameAudioWithLRC {
		return errors.New("未开启「允许重命名音频文件」")
	}
	p := core.Str(track["path"])
	policy := store.LoadRootPolicy()
	if !policy.CheckLoose(p).Allow {
		return errors.New("音频路径不在音乐目录内，已拒绝重命名")
	}
	expected := scan.AudioRenameTarget(track)
	if expected == "" {
		return errors.New("缺少音频标题标签，无法生成目标文件名")
	}
	dest := filepath.Join(filepath.Dir(p), expected)
	out["kind"] = RenameKindAudio
	out["old_path"] = p
	out["new_path"] = dest
	if core.AbsEqual(dest, p) {
		out["status"] = RenameSkip
		out["reason"] = "无需重命名"
		return nil
	}
	if _, err := os.Stat(dest); err == nil {
		out["status"] = RenameConflict
		out["reason"] = "目标音频已存在：" + expected
		return nil
	}
	return planAudioLyric(out, track, p, policy, expected)
}

// planAudioLyric 算随音频改名的歌词：优先用曲目记录的 .lrc，没有就找同名旧歌词。
func planAudioLyric(out map[string]any, track map[string]any, audio string, policy *store.RootPolicy, expected string) error {
	oldStem := strings.TrimSuffix(filepath.Base(audio), filepath.Ext(audio))
	newStem := strings.TrimSuffix(expected, filepath.Ext(expected))
	curLrc := core.Str(track["lrc_path"])
	if curLrc == "" {
		if candidate := filepath.Join(filepath.Dir(audio), oldStem+".lrc"); fileExists(candidate) {
			curLrc = candidate
		}
	}
	newLrc := filepath.Join(filepath.Dir(audio), newStem+".lrc")
	out["old_lrc"] = curLrc
	out["new_lrc"] = newLrc
	if curLrc != "" && !policy.CheckLoose(curLrc).Allow {
		return errors.New("歌词路径不在音乐目录内，已拒绝重命名")
	}
	moveLrc, adoptLrc := false, false
	if curLrc != "" && !core.AbsEqual(curLrc, newLrc) {
		if _, err := os.Lstat(newLrc); err == nil {
			if err := adoptableLrcError(newLrc, core.Str(track["id"]), "目标歌词已不存在："); err != nil {
				return err
			}
			adoptLrc = true
		} else {
			moveLrc = true
		}
	}
	out["move_lrc"] = moveLrc
	out["adopt_lrc"] = adoptLrc
	return nil
}
func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// lrcOwnedByOther 判断歌词文件是否已被曲库里另一首曲目（id != selfID）用作
// lrc_path。曲库未初始化/读不到时按「没被占用」处理，保持原行为。
func lrcOwnedByOther(lrcPath, selfID string) bool {
	if lrcPath == "" {
		return false
	}
	owned := false
	store.DbRead(func(lib *model.Library) {
		for id, t := range lib.Tracks {
			if id == selfID {
				continue
			}
			if core.AbsEqual(t.LrcPath, lrcPath) {
				owned = true
				return
			}
		}
	})
	return owned
}
