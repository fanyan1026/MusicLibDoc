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
func PlanRenameAction(track Obj, action string, issue Obj) (Obj, error) {
	out := Obj{
		"id": core.Str(track["id"]), "name": core.Str(track["name"]),
		"action": action, "status": RenamePlan,
	}
	switch action {
	case "adopt_named_lrc":
		// 扫描已经确认同目录存在规范歌词：不改名任何文件，只把曲目指过去。
		target := core.Str(scan.GetExtra(issue)["target_lrc"])
		if target == "" {
			return nil, errors.New("没有找到可改用的规范歌词")
		}
		if _, err := os.Stat(target); err != nil {
			return nil, errors.New("规范歌词已不存在：" + filepath.Base(target))
		}
		if err := requireMusicPath(target); err != nil {
			return nil, err
		}
		out["kind"] = RenameKindAdopt
		out["old_path"] = core.Str(track["lrc_path"])
		out["new_path"] = core.Str(track["lrc_path"])
		out["adopt_path"] = target
		out["reason"] = "同目录已有同名歌词，将直接改用（原歌词保留）"
		return out, nil

	case "rename_lrc":
		p := core.Str(track["lrc_path"])
		audio := core.Str(track["path"])
		if p == "" || audio == "" {
			return nil, errors.New("缺少音频或歌词路径，无法计算目标文件名")
		}
		// 与执行侧完全一致：歌词只跟随音频主文件名，不按标签生成目标名。
		expected := strings.TrimSuffix(filepath.Base(audio), filepath.Ext(audio)) + ".lrc"
		dest := filepath.Join(filepath.Dir(p), expected)
		out["kind"] = RenameKindLrc
		out["old_path"] = p
		out["new_path"] = dest
		if core.AbsEqual(dest, p) {
			out["status"] = RenameSkip
			out["reason"] = "文件名已符合规范"
			return out, nil
		}
		if err := requireMusicPath(p, audio, dest); err != nil {
			return nil, err
		}
		if _, err := os.Stat(dest); err == nil {
			// 与执行侧一致：目标已存在时改用，不新建也不覆盖。
			out["kind"] = RenameKindAdopt
			out["new_path"] = p
			out["adopt_path"] = dest
			out["reason"] = "同目录已有同名歌词，将直接改用（原歌词保留）"
		}
		return out, nil

	case "rename_audio":
		cfg := store.LoadConfig()
		if !store.CfgBool(cfg, "rename_audio_with_lrc") {
			return nil, errors.New("未开启「允许重命名音频文件」")
		}
		p := core.Str(track["path"])
		dirs := core.ParseStringList(cfg["music_dirs"])
		if !store.SafeInside(p, dirs) {
			return nil, errors.New("音频路径不在音乐目录内，已拒绝重命名")
		}
		expected := scan.AudioRenameTarget(track)
		if expected == "" {
			return nil, errors.New("缺少音频标题标签，无法生成目标文件名")
		}
		dest := filepath.Join(filepath.Dir(p), expected)
		out["kind"] = RenameKindAudio
		out["old_path"] = p
		out["new_path"] = dest
		if core.AbsEqual(dest, p) {
			out["status"] = RenameSkip
			out["reason"] = "无需重命名"
			return out, nil
		}
		if _, err := os.Stat(dest); err == nil {
			// 执行侧遇到目标已存在会中止，规划阶段必须提前标成冲突。
			out["status"] = RenameConflict
			out["reason"] = "目标音频已存在：" + expected
			return out, nil
		}
		oldStem := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
		newStem := strings.TrimSuffix(expected, filepath.Ext(expected))
		curLrc := core.Str(track["lrc_path"])
		if curLrc == "" {
			if candidate := filepath.Join(filepath.Dir(p), oldStem+".lrc"); fileExists(candidate) {
				curLrc = candidate
			}
		}
		newLrc := filepath.Join(filepath.Dir(p), newStem+".lrc")
		out["old_lrc"] = curLrc
		out["new_lrc"] = newLrc
		if curLrc != "" && !store.SafeInside(curLrc, dirs) {
			return nil, errors.New("歌词路径不在音乐目录内，已拒绝重命名")
		}
		moveLrc, adoptLrc := false, false
		if curLrc != "" && !core.AbsEqual(curLrc, newLrc) {
			if fi, err := os.Stat(newLrc); err == nil {
				if fi.IsDir() {
					return nil, errors.New("目标歌词路径是目录，无法改用同名歌词：" + filepath.Base(newLrc))
				}
				adoptLrc = true
			} else {
				moveLrc = true
			}
		}
		out["move_lrc"] = moveLrc
		out["adopt_lrc"] = adoptLrc
		return out, nil
	}
	return nil, errors.New("不支持的重命名动作：" + action)
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
