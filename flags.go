package main

// 人工标记（纯音乐 / 非双语 / 已处理）与「复核结论重新挂回问题」。
// 标记存在曲目记录的 manual 字段里，规则与 Python 版一致：
// 歌词文件指纹变了，标记自动失效。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func jsonMarshal(v interface{}) ([]byte, error) { return json.Marshal(v) }

func cloneObj(src Obj) Obj {
	b, err := json.Marshal(src)
	if err != nil {
		return src
	}
	var out Obj
	if json.Unmarshal(b, &out) == nil {
		return out
	}
	return src
}

func manualOf(rec Obj) Obj {
	if rec == nil {
		return nil
	}
	if m, ok := rec["manual"].(Obj); ok {
		return m
	}
	return nil
}

// lyricLocked 表示歌词已人工确认/手动标记，默认不允许下载任务覆盖。
func lyricLocked(rec Obj) bool {
	if rec == nil {
		return false
	}
	if b, _ := rec["perfect"].(bool); b {
		return true
	}
	return len(manualOf(rec)) > 0
}

func fileSig(path string) string {
	if path == "" {
		return ""
	}
	if st, err := os.Stat(path); err != nil || st.IsDir() {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return md5Hex(b)
}

var lyricCodes = map[string]bool{
	"lyric_missing": true, "lrc_orphan": true, "lrc_wrong": true, "lrc_axis_doubt": true,
	"encoding_bad": true, "no_timeline": true, "timeline_invalid": true, "tag_mismatch": true,
	"lrc_no_title": true, "traditional_text": true,
}

func dropLyricIssues(rec Obj, keepInstrumental bool) {
	// 必须初始化为空切片而非 nil：nil slice 经 JSON 序列化成 null，
	// 前端 patchLocalTrack 用 Object.assign 覆盖后 t.issues 变 null，
	// renderDetail 里 t.issues.length 会抛「Cannot read properties of null」。
	keep := []Obj{}
	for _, i := range issueList(rec) {
		code := str(i["code"])
		if lyricCodes[code] {
			continue
		}
		if code == "instrumental" && !keepInstrumental {
			continue
		}
		keep = append(keep, i)
	}
	setIssues(rec, keep)
	recomputeStatus(rec)
}

// isPlaceholderLrc 判断一份 .lrc 是否已经是「纯音乐，请欣赏」占位歌词。
// 用两个特征串一起判断，降低误把真实歌词当占位的概率。
func isPlaceholderLrc(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	s := string(b)
	return strings.Contains(s, "纯音乐，请欣赏") && strings.Contains(s, "[by:乐库医生]")
}

// writePlaceholderEx 确保纯音乐有一份占位歌词。
//   - overwrite=true：目标 .lrc 已存在且不是占位歌词时，先备份再覆盖为占位歌词
//     （用于人工标记纯音乐：纯音乐被错配挂上带歌词的 .lrc 时要纠偏）。
//   - overwrite=false：目标已存在就跳过（用于扫描恢复标记、批量自动写占位，
//     这两处绝不能覆盖用户后来放进来的歌词）。
//
// 返回 (path, replaced, ok)：replaced 表示本次是否覆盖/新建了文件；ok 表示写盘成功
// （dryRun 下不写盘但按成功处理，供前端预检提示）。
// 与候选保存/自动任务共享同一路径锁，并用临时文件原子替换，避免 0 字节
// 半截占位歌词被识别，也避免两处并发写同一 .lrc 时 last-wins。
func writePlaceholderEx(rec Obj, overwrite, dryRun bool) (string, bool, bool) {
	path := str(rec["path"])
	if path == "" {
		return "", false, false
	}
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	target := filepath.Join(filepath.Dir(path), safeFilename(base)+".lrc")
	unlock := lockPath(target)
	defer unlock()

	title := orDefault(str(rec["title"]), base)
	text := fmt.Sprintf(instrumentalLrc, title, str(rec["artist"]), str(rec["album"]))

	if _, err := os.Stat(target); err == nil {
		// 目标已存在：已是占位歌词则幂等跳过；不允许覆盖则跳过。
		if !overwrite || isPlaceholderLrc(target) {
			return target, false, true
		}
		// 已有非占位歌词，本次要纠偏：预检不写盘，正式执行先备份再覆盖。
		if dryRun {
			return target, true, true
		}
		backupDir := ""
		if cfgBool(loadConfig(), "auto_backup") {
			backupDir = newBackupDir()
		}
		if err := writeTextWithBackup(target, text, backupDir); err != nil {
			return "", false, false
		}
		return target, true, true
	}

	// 目标不存在：新建占位歌词。
	if dryRun {
		return target, false, true
	}
	if err := atomicWrite(target, text); err != nil {
		return "", false, false
	}
	return target, false, true
}

// writePlaceholder 仅在没有占位歌词时新建，不覆盖已有歌词。
// 保留给「扫描恢复标记 / 批量自动写占位」调用，避免它们误覆盖用户歌词。
func writePlaceholder(rec Obj) string {
	p, _, _ := writePlaceholderEx(rec, false, false)
	return p
}

func setFlag(rec Obj, name string, on bool, dryRun bool) (bool, string) {
	rec["flags_at"] = time.Now().Unix()
	manual := Obj{}
	for k, v := range manualOf(rec) {
		manual[k] = v
	}
	switch name {
	case "instrumental":
		if on {
			manual["instrumental"] = true
			manual["instrumental_at"] = time.Now().Unix()
			rec["manual"] = manual
			rec["instrumental"] = true
			rec["instrumental_by"] = "手动标记"
			// 人工标记纯音乐：即使已有歌词也要确保是占位歌词。纯音乐常被错误刮削
			// 挂上一份带歌词的 .lrc，这里纠偏成占位歌词（先备份再覆盖）。
			// dryRun 只预检：不能改 rec 的歌词字段，否则前端 patchLocalTrack 会把
			// 没真正落盘的路径显示成已替换。
			p, replaced, ok := writePlaceholderEx(rec, true, dryRun)
			if ok && p != "" && !dryRun {
				rec["lrc_path"] = p
				rec["lrc_name"] = lrcNameOf(p)
				if replaced {
					rec["edited_at"] = time.Now().Unix()
				}
			}
			dropLyricIssues(rec, true)
			if !ok || (!dryRun && str(rec["lrc_path"]) == "") {
				return true, "已标记纯音乐，但占位歌词写入失败（目录可能没有写权限）"
			}
			if dryRun {
				if replaced {
					return true, "预检：将把现有歌词替换为纯音乐占位歌词（原歌词会先备份）"
				}
				return true, "预检：将为纯音乐生成占位歌词"
			}
			if replaced {
				return true, "已标记纯音乐，错配歌词已替换为占位歌词（原歌词已备份）"
			}
			return true, "已标记纯音乐，并已确保有占位歌词"
		}
		delete(manual, "instrumental")
		delete(manual, "instrumental_at")
		rec["manual"] = manual
		rec["instrumental"] = false
		rec["instrumental_by"] = ""
		return true, "已取消纯音乐标记"
	case "notbilingual":
		if on {
			p := str(rec["lrc_path"])
			if p == "" {
				return false, "这首歌还没有歌词文件，不能标记非双语"
			}
			manual["notbilingual"] = true
			manual["notbilingual_sig"] = fileSig(p)
			manual["notbilingual_at"] = time.Now().Unix()
			rec["manual"] = manual
			rec["notbilingual"] = true
			dropIssue(rec, "bilingual_unmerged")
			recomputeStatus(rec)
			return true, "已标记「非双语」，这首歌不再报双语未整理"
		}
		delete(manual, "notbilingual")
		delete(manual, "notbilingual_sig")
		delete(manual, "notbilingual_at")
		rec["manual"] = manual
		rec["notbilingual"] = false
		delete(rec, "notbilingual_note")
		return true, "已取消「非双语」标记，下次扫描会重新判定"
	case "perfect":
		if on {
			p := str(rec["lrc_path"])
			if p == "" {
				return false, "这首歌还没有歌词文件，不能标记为已处理"
			}
			manual["perfect"] = true
			manual["perfect_sig"] = fileSig(p)
			manual["perfect_at"] = time.Now().Unix()
			rec["manual"] = manual
			rec["perfect"] = true
			setIssues(rec, []Obj{})
			recomputeStatus(rec)
			return true, "已标记为已处理，后续库没变化时跳过处理"
		}
		delete(manual, "perfect")
		delete(manual, "perfect_sig")
		delete(manual, "perfect_at")
		rec["manual"] = manual
		rec["perfect"] = false
		return true, "已取消「已处理」标记"
	}
	return false, "未知标记：" + name
}

func applyManual(rec Obj, manual, recManual Obj) Obj {
	if manual == nil {
		manual = recManual
	}
	if len(manual) == 0 {
		return rec
	}
	m := Obj{}
	for k, v := range manual {
		m[k] = v
	}
	rec["manual"] = m
	if b, _ := m["instrumental"].(bool); b {
		rec["instrumental"] = true
		rec["instrumental_by"] = "手动标记"
		dropLyricIssues(rec, true)
		if str(rec["lrc_path"]) == "" {
			if p := writePlaceholder(rec); p != "" {
				rec["lrc_path"] = p
			}
		}
	}
	if b, _ := m["notbilingual"].(bool); b {
		cur := fileSig(str(rec["lrc_path"]))
		if cur != "" && cur == str(m["notbilingual_sig"]) {
			rec["notbilingual"] = true
			dropIssue(rec, "bilingual_unmerged")
			recomputeStatus(rec)
		} else {
			rec["notbilingual"] = false
			rec["notbilingual_note"] = "歌词文件已变更，「非双语」标记自动失效"
			delete(m, "notbilingual")
			delete(m, "notbilingual_sig")
		}
	}
	if b, _ := m["perfect"].(bool); b {
		cur := fileSig(str(rec["lrc_path"]))
		if cur != "" && cur == str(m["perfect_sig"]) {
			rec["perfect"] = true
			setIssues(rec, []Obj{})
			recomputeStatus(rec)
		} else {
			rec["perfect"] = false
			rec["perfect_note"] = "歌词文件已变更，已处理标记自动失效"
			delete(m, "perfect")
			delete(m, "perfect_sig")
		}
	}
	return rec
}

// applyVerdict 把库里存的联网核对结论重新挂回 issues（歌词改过/规则变了就作废）。
func applyVerdict(rec Obj, rules string) bool {
	v, _ := rec["verify"].(Obj)
	if v == nil || str(v["status"]) == "" {
		return false
	}
	if rules != "" && str(v["rules"]) != rules {
		return false
	}
	if !sameSig(v["sig"], fileSig(str(rec["lrc_path"]))) {
		return false
	}
	dropIssue(rec, "lrc_wrong")
	status := str(v["status"])
	if status != "wrong" && status != "warn" {
		return false
	}
	level := "medium"
	if status == "wrong" {
		level = "high"
	}
	detail := orDefault(str(v["detail"]), "与平台歌词内容对不上")
	addIssue(rec, "lrc_wrong", level, detail, "replace_lyric",
		Obj{"reason": "content", "sim": numOr(v["sim"], 0), "source": str(v["source"])})
	return true
}

// applyCompare 把「已有歌词比对」的存疑结论重新挂回。
func applyCompare(rec Obj, rules string) bool {
	c, _ := rec["compare"].(Obj)
	if c == nil || str(c["verdict"]) == "" {
		return false
	}
	if !sameSig(c["sig"], fileSig(str(rec["lrc_path"]))) {
		return false
	}
	dropIssue(rec, "lrc_axis_doubt")
	if str(c["verdict"]) != "doubt" {
		return false
	}
	detail := orDefault(str(c["detail"]), "本地与平台时间轴不一致，需试听确认")
	addIssue(rec, "lrc_axis_doubt", "medium", detail, "replace_lyric",
		Obj{"reason": "axis_doubt", "cov": numOr(c["cov"], 0), "source": str(c["source"]), "at": numOr(c["at"], 0)})
	return true
}

func numOr(v interface{}, def float64) float64 { return core.NumOr(v, def) }
