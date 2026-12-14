package fix

// 修复动作：与 Python 版 13 个动作一一对应。
// 写文件统一走 store.TxWrite：同目录留底 → 写入 → 读回校验 → 失败自动还原；
// 写音频标签时「只留一份 LYRICS」的规则在这里落地。

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/match"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// Obj 沿用 core 的通用字典别名。
type Obj = core.Obj

// ErrNoChange 表示动作检查后确认「本来就是目标状态」，没有任何写入。
// 调用方必须把它计入 skipped 而不是 applied，否则用户会看到
// 「已处理 N 首」但文件一个字节都没动（预检/抬头已一致等场景）。
var ErrNoChange = errors.New("无需修改")

// WriteTextVerified 写回歌词文本，并做一次「写完读回来比对」的校验：
// 不一致就自动还原成写入前的内容。校验通过后临时留底立即删除，不产生备份。
// （音频标签写入本身已经是 staging + verify + rename，见 media.write_tags.go，
// 不需要再包一层。）
func WriteTextVerified(path, text string) error {
	// 修歌词时保留原文件的换行风格。以前所有输出统一 LF，Windows/老工具
	// 生成的 CRLF 歌词会被整份改掉，diff 看起来像全文件重写。
	final := text
	if raw, err := os.ReadFile(path); err == nil { // #nosec G304 -- path 为已入库歌词文件，修复入口已校验音乐目录
		final = applyLRCNewline(text, lrcNewline(raw))
	}
	err := store.TxWrite(path, func() error {
		return store.AtomicWrite(path, final)
	}, func(p string) error {
		got, err := os.ReadFile(p) // #nosec G304 -- 刚写入的歌词文件
		if err != nil {
			return core.NewDetailError("lrc_readback_io", err, core.Obj{"path": filepath.Base(p), "detail": err.Error()})
		}
		if string(got) != final {
			msg := fmt.Sprintf("读回内容与写入不一致（写入 %d 字节，读回 %d 字节）", len(final), len(got))
			return core.NewDetailError("lrc_write_verify_failed", errors.New(msg), core.Obj{"written": len(final), "read": len(got)})
		}
		return nil
	})
	if err != nil {
		if _, ok := core.DetailErrorOf(err); ok {
			return err
		}
		return core.NewDetailError("lrc_write_io", err, core.Obj{"path": filepath.Base(path), "detail": err.Error()})
	}
	return nil
}

// WriteTextLocked 在路径锁内做一次带校验的文本写入。曲库扫描/批量任务会并发
// 处理不同曲目，但同一个 .lrc 可能被候选保存与自动任务同时写，统一在这里串行化。
// WriteTextWithBackup 覆盖已有歌词前先留一份 .bak，再做带校验的写入。
// 机器输出（补抬头/繁简/双语合并/补轴/内嵌导出）覆盖用户校对过的歌词后
// 必须留一份可恢复副本，UI 文案承诺的「覆盖前会留底」才算兑现。
// 内容相同不留；新文件（无旧内容）也不留。
func WriteTextWithBackup(path, text string) error {
	if old, err := os.ReadFile(path); err == nil && len(old) > 0 && // #nosec G304 -- path 为已校验音乐目录内歌词
		strings.TrimSpace(string(old)) != strings.TrimSpace(text) {
		// #nosec G306 -- 备份跟随原歌词文件，0644 可读即可
		if berr := os.WriteFile(path+".bak", old, 0o644); berr != nil { // #nosec G703 -- 备份路径由已校验目标派生
			Logf("WARN", "Failed to write lyrics backup: "+path+".bak："+berr.Error())
		}
	}
	return WriteTextVerified(path, text)
}

func WriteTextLocked(path, text string) error {
	unlock := store.LockPath(path)
	defer unlock()
	return WriteTextWithBackup(path, text)
}

func lrcNewline(raw []byte) string {
	if bytes.Contains(raw, []byte("\r\n")) {
		return "\r\n"
	}
	if bytes.Contains(raw, []byte("\r")) && !bytes.Contains(raw, []byte("\n")) {
		return "\r"
	}
	return "\n"
}

func applyLRCNewline(text, eol string) string {
	if eol == "" || eol == "\n" {
		return text
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	return strings.ReplaceAll(text, "\n", eol)
}

func ReadLrcText(path string) (string, string, error) {
	raw, err := os.ReadFile(path) // #nosec G304 -- path 为已入库歌词文件，调用方已校验音乐目录
	if err != nil {
		return "", "", err
	}
	info := core.DetectEncoding(raw)
	return info.Text, info.Encoding, nil
}

// ---------------- 各动作 ----------------

func ActConvertEncoding(track Obj, issue Obj, dryRun bool) (string, error) {
	p := core.Str(track["lrc_path"])
	if _, err := os.Stat(p); err != nil {
		return "", errors.New("歌词文件不存在")
	}
	text, enc, err := ReadLrcText(p)
	if err != nil {
		return "", err
	}
	text = core.NormalizeText(text)
	// DetectEncoding 返回的名字是小写的 "utf-8"，这里必须大小写无关地比：
	// 以前写成 "UTF-8" 让这个短路永远不成立，本来不用转码的歌词每点一次都会被
	// 原地重写一遍、还报一句「编码 utf-8 → UTF-8」，把「已修复」变成噪音。
	if strings.EqualFold(enc, "utf-8") {
		if raw, rerr := os.ReadFile(p); rerr == nil && string(raw) == text { // #nosec G304 -- 已入库歌词文件
			return "", ErrNoChange
		}
	}
	if !dryRun {
		if err := WriteTextLocked(p, text); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("编码 %s → UTF-8，%d 行", enc, len(strings.Split(strings.TrimSpace(text), "\n"))), nil
}

func ActRepairTimeline(track Obj, issue Obj, dryRun bool) (string, error) {
	p := core.Str(track["lrc_path"])
	text, _, err := ReadLrcText(p)
	if err != nil {
		return "", err
	}
	parsed := core.ParseText(text)
	if !parsed.HasTimeline {
		return "", errors.New("没有时间轴，无法清理，建议重新下载")
	}
	before := len(parsed.Entries)
	out := core.CleanTimeline(parsed, core.NumOr(track["duration"], 0))
	after := len(core.ParseText(out).Entries)
	// 清理必须防止「一清到底」：duration 偏小（旧库记录或其它格式时长异常）
	// 会把整份歌词当越界删到只剩抬头，而写入前的校验备份随即被丢弃，无法恢复。
	if after == 0 {
		return "", errors.New("清理后没有剩下任何歌词行，已拒绝写回，请核对时长")
	}
	if before >= 10 && after*2 < before {
		return "", fmt.Errorf("清理后行数从 %d 降到 %d（不足一半），疑似时长异常，已拒绝写回；如确认要清理请先核对曲目时长", before, after)
	}
	if after == before && out == text {
		return "", ErrNoChange
	}
	if !dryRun {
		if err := WriteTextLocked(p, out); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("时间轴清理：%d → %d 行", before, after), nil
}

func ActMergeBilingual(track Obj, issue Obj, dryRun bool, mode string) (string, error) {
	p := core.Str(track["lrc_path"])
	if st, err := os.Stat(p); err != nil || st.IsDir() {
		return "", errors.New("没有可整理的歌词文件")
	}
	text, _, err := ReadLrcText(p)
	if err != nil {
		return "", err
	}
	parsed := core.ParseText(core.NormalizeText(text))
	out, changed := core.StandardizeBilingualMode(parsed, core.BilingualGap, mode)
	if changed == 0 {
		return "", ErrNoChange
	}
	if !dryRun {
		if err := WriteTextLocked(p, out); err != nil {
			return "", err
		}
	}
	dups := len(core.DuplicateLines(parsed.Entries, core.DupTsTol))
	var bits []string
	if changed-dups > 0 {
		bits = append(bits, fmt.Sprintf("%d 处中英对已整理为「%s」", changed-dups, core.BilingualModeLabel(mode)))
	}
	if dups > 0 {
		bits = append(bits, fmt.Sprintf("清掉 %d 处重复行", dups))
	}
	msg := "双语整理：" + strings.Join(bits, "，")
	if dryRun {
		msg += "（预检，未写入）"
	}
	return msg, nil
}

func ActZhConvert(track Obj, dryRun bool, toTrad bool) (string, error) {
	p := core.Str(track["lrc_path"])
	if st, err := os.Stat(p); err != nil || st.IsDir() {
		return "", errors.New("没有可转换的歌词文件")
	}
	text, _, err := ReadLrcText(p)
	if err != nil {
		return "", err
	}
	text = core.NormalizeText(text)
	var conv string
	if toTrad {
		conv = core.ToTraditional(text)
	} else {
		conv = core.ToSimplified(text)
	}
	// 简繁替换会改变文本长度，按 rune 下标逐位比对会数错；改为按行比对，
	// 统计真正被改写的行数（同一行内多处替换只算一行，宁可少说不多说）。
	n := 0
	la := strings.Split(text, "\n")
	lb := strings.Split(conv, "\n")
	for i := 0; i < len(la) && i < len(lb); i++ {
		if la[i] != lb[i] {
			n++
		}
	}
	if n == 0 {
		return "", ErrNoChange
	}
	if !dryRun {
		if err := WriteTextLocked(p, conv); err != nil {
			return "", err
		}
	}
	name := "繁转简"
	if toTrad {
		name = "简转繁"
	}
	msg := fmt.Sprintf("%s：%d 行有改动", name, n)
	if dryRun {
		msg += "（预检，未写入）"
	} else {
		msg += "，已写回 UTF-8"
	}
	return msg, nil
}

func requireMusicPath(paths ...string) error {
	dirs := core.ParseStringList(store.LoadConfig()["music_dirs"])
	for _, p := range paths {
		if p == "" {
			continue
		}
		if !store.SafeInside(p, dirs) {
			return errors.New("路径不在音乐目录内，已拒绝操作")
		}
	}
	return nil
}

func ActAdoptLrc(track Obj, issue Obj, dryRun bool) (string, error) {
	guess := core.Str(scan.GetExtra(issue)["guess_lrc"])
	// 扫描把孤立歌词存进 db["orphans"]，从不写成曲目 issue，所以这里必须自己
	// 找回候选，否则「配对歌词」这个动作在 Go 版里 100% 失败。
	if guess == "" {
		guess = findOrphanLrcForTrack(track)
		if guess == "" {
			return "", errors.New("没有找到疑似同名的孤立歌词")
		}
	}
	if _, err := os.Stat(guess); err != nil {
		return "", errors.New("疑似歌词文件已不存在：" + filepath.Base(guess))
	}
	audioStem := strings.TrimSuffix(core.Str(track["path"]), filepath.Ext(core.Str(track["path"])))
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
	// 此时退化成复制 + 校验 + 删源文件，不能直接失败。
	unlock := store.LockPath(dest)
	defer unlock()
	if err := moveFileVerified(guess, dest); err != nil {
		return "", err
	}
	removeOrphanLrc(guess)
	track["lrc_path"] = dest
	track["lrc_name"] = filepath.Base(dest)
	track["edited_at"] = time.Now().Unix()
	return fmt.Sprintf("歌词改名 → %s（由 %s 配对）", filepath.Base(dest), filepath.Base(guess)), nil
}

// findOrphanLrcForTrack 在 db["orphans"]（扫描发现的孤立歌词）里挑一首候选：
// 只认同目录，且文件名（去扩展名）与音频同名或互相包含。
func findOrphanLrcForTrack(track Obj) string {
	audioPath := core.Str(track["path"])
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
	if tt := core.NormKey(core.Str(track["title"])); tt != "" && tt != stem {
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
			case strings.Contains(cs, s) || strings.Contains(s, cs):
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
	store.DbRead(func(db Obj) {
		switch list := db["orphans"].(type) {
		case []string:
			out = append(out, list...)
		case []interface{}:
			for _, it := range list {
				if s := core.Str(it); s != "" {
					out = append(out, s)
				}
			}
		}
	})
	return out
}

func removeOrphanLrc(p string) {
	_ = store.DbWrite(func(db Obj) {
		switch list := db["orphans"].(type) {
		case []string:
			keep := make([]string, 0, len(list))
			for _, s := range list {
				if !core.AbsEqual(s, p) {
					keep = append(keep, s)
				}
			}
			db["orphans"] = keep
		case []interface{}:
			keep := make([]interface{}, 0, len(list))
			for _, it := range list {
				if s := core.Str(it); s != "" && core.AbsEqual(s, p) {
					continue
				}
				keep = append(keep, it)
			}
			db["orphans"] = keep
		}
	})
}

// addOrphanLrc 把不再被任何曲目引用的歌词登记进 db["orphans"]，
// 避免「改用同名歌词」后旧文件在扫描前一直不出现在待配对列表里。
func addOrphanLrc(p string) {
	if p == "" {
		return
	}
	if _, err := os.Stat(p); err != nil {
		return
	}
	_ = store.DbWrite(func(db Obj) {
		switch list := db["orphans"].(type) {
		case []string:
			for _, s := range list {
				if core.AbsEqual(s, p) {
					return
				}
			}
			db["orphans"] = append(list, p)
		case []interface{}:
			for _, it := range list {
				if core.AbsEqual(core.Str(it), p) {
					return
				}
			}
			db["orphans"] = append(list, p)
		case nil:
			// 新库/还没扫过的库没有 orphans 字段。以前这里什么都不做，于是
			// 「改用同名歌词」把曲目指到新文件后，旧歌词既没进待配对列表、
			// 也不出现在孤立歌词统计里，直到下一次全量扫描才凭空冒出来。
			db["orphans"] = []string{p}
		}
	})
}

// moveFileVerified 把歌词移到目标路径：先 rename；EXDEV 等失败时退化为
// 复制 → 读回校验 → 删源，避免孤立歌词在另一个挂载点时永远配不上。
func moveFileVerified(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	raw, err := os.ReadFile(src) // #nosec G304 -- src 为已校验音乐目录内歌词
	if err != nil {
		return err
	}
	if err := store.AtomicWrite(dst, string(raw)); err != nil {
		return err
	}
	got, err := os.ReadFile(dst) // #nosec G304 -- 刚写入的目标歌词
	if err != nil || !bytes.Equal(got, raw) {
		_ = os.Remove(dst)
		return errors.New("复制歌词后读回校验失败，已放弃改名")
	}
	if err := os.Remove(src); err != nil {
		return fmt.Errorf("歌词已复制到 %s，但删除原文件失败：%v", filepath.Base(dst), err)
	}
	return nil
}

func ActRenameLrc(track Obj, issue Obj, dryRun bool) (string, error) {
	// 目标路径统一由 PlanRenameAction 计算，保证规划与执行只此一套逻辑。
	pl, err := PlanRenameAction(track, "rename_lrc", issue)
	if err != nil {
		return "", err
	}
	p := core.Str(pl["old_path"])
	dest := core.Str(pl["new_path"])
	expected := filepath.Base(dest)
	if core.Str(pl["status"]) == RenameSkip {
		if filepath.Base(p) == expected {
			return "", ErrNoChange
		}
	}
	if core.Str(pl["kind"]) == RenameKindAdopt {
		// 目标文件已存在时不再直接报错：同目录里可能已经有按规范命名的
		// 歌词（另一个版本/之前刮削留下的），直接改用即可，原文件保留不删除。
		return ActAdoptNamedLrc(track, Obj{"extra": Obj{"target_lrc": core.Str(pl["adopt_path"])}}, dryRun)
	}
	if !dryRun {
		if err := os.Rename(p, dest); err != nil {
			return "", err
		}
		track["lrc_path"] = dest
		track["lrc_name"] = filepath.Base(dest)
		track["edited_at"] = time.Now().Unix()
	}
	return fmt.Sprintf("歌词改名 → %s（由 %s 改名）", expected, filepath.Base(p)), nil
}

// ActAdoptNamedLrc 把曲目指向同目录里已存在的规范命名歌词，不移动、不覆盖任何文件。
// 用于“文件名不符”但目标 .lrc 已经存在的情况：此时再做 os.Rename 只会撞名失败。
func ActAdoptNamedLrc(track Obj, issue Obj, dryRun bool) (string, error) {
	target := core.Str(scan.GetExtra(issue)["target_lrc"])
	if target == "" {
		return "", errors.New("没有找到可改用的规范歌词")
	}
	if _, err := os.Stat(target); err != nil {
		return "", errors.New("规范歌词已不存在：" + filepath.Base(target))
	}
	if err := requireMusicPath(target); err != nil {
		return "", err
	}
	if !dryRun {
		// 旧歌词不再被本曲目引用：登记为孤立歌词，页面统计与「歌词待配对」
		// 列表在下次扫描前就保持一致（扫描后会按实际磁盘重算）。
		if old := core.Str(track["lrc_path"]); old != "" && !core.AbsEqual(old, target) {
			addOrphanLrc(old)
		}
		track["lrc_path"] = target
		track["lrc_name"] = filepath.Base(target)
		track["edited_at"] = time.Now().Unix()
	}
	return fmt.Sprintf("改用同名歌词「%s」（原文件保留）", filepath.Base(target)), nil
}

func lrcMetaValue(track Obj, rawKey, fallbackKey string) string {
	// 新扫描记录会带 tag_* 原始音频标签；显式存在但为空时不再回落到
	// 文件名/目录兜底值，避免把文件名当元数据写进 LRC 抬头。
	if v, ok := track[rawKey]; ok {
		return strings.TrimSpace(core.Str(v))
	}
	return strings.TrimSpace(core.Str(track[fallbackKey]))
}

func ActFixLrcMeta(track Obj, issue Obj, dryRun bool) (string, error) {
	p := core.Str(track["lrc_path"])
	// lrc_path 可能被历史数据写坏；改写前必须确认目标仍在音乐目录内，
	// 否则这里会去改写音乐目录外的任意文本文件（同类动作与终处理已有此校验）。
	if err := requireMusicPath(p); err != nil {
		return "", err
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
	for _, ln := range strings.Split(text, "\n") {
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
	if err := WriteTextLocked(p, out); err != nil {
		return "", err
	}
	return fmt.Sprintf("已同步 LRC 抬头：ti=%s ar=%s al=%s", final["ti"], final["ar"], final["al"]), nil
}

func SaveLyricWithOptions(track Obj, text string, dryRun bool, opt core.LyricWriteOptions) (string, int, error) {
	text = core.FinalizeLyricText(track, text, opt)
	if !core.HasEffectiveLyricText(text) {
		return "", 0, errors.New("候选歌词没有时间轴或有效歌词正文，已拒绝写入")
	}
	target := core.Str(track["lrc_path"])
	if target == "" {
		stem := strings.TrimSuffix(filepath.Base(core.Str(track["path"])), filepath.Ext(core.Str(track["path"])))
		target = filepath.Join(filepath.Dir(core.Str(track["path"])), stem+".lrc")
	}
	if dirs := core.ParseStringList(store.LoadConfig()["music_dirs"]); !store.SafeInside(target, dirs) || !store.SafeInside(core.Str(track["path"]), dirs) {
		return "", 0, errors.New("歌词目标路径不在音乐目录内，已拒绝写入")
	}
	if !dryRun {
		// 候选保存、自动下载与手动修复可能同时写同一个 .lrc；统一按目标路径
		// 加锁，避免两个写入方 last-wins 把已校对的歌词覆盖掉。
		unlock := store.LockPath(target)
		defer unlock()
		// 覆盖已有 .lrc 前先留一份 .bak：用户手写的翻译/校对/offset 一旦被
		// 自动补轴或整批重下覆盖就找不回来了，而自动补轴是无人值守路径。
		if old, err := os.ReadFile(target); err == nil && len(old) > 0 && // #nosec G304 -- target 已通过 SafeInside 音乐目录校验
			strings.TrimSpace(string(old)) != strings.TrimSpace(text) {
			// #nosec G306 -- 备份跟随原歌词文件，只需 0644 可读
			if berr := os.WriteFile(target+".bak", old, 0o644); berr != nil { // #nosec G703 -- 同上，备份路径由已校验目标派生
				Logf("WARN", "Failed to write lyrics backup: "+target+".bak："+berr.Error())
			}
		}
		if err := WriteTextVerified(target, text); err != nil {
			return "", 0, err
		}
		// 记录歌词写入时间，扫描合并据此判断当前库里的路径/签名比扫描快照新。
		track["edited_at"] = time.Now().Unix()
	}
	return target, len(core.ParseText(text).Entries), nil
}

func ActReplaceLyric(track Obj, issue Obj, dryRun bool, opt core.LyricWriteOptions) (string, error) {
	cfg := store.LoadConfig()
	pr := match.ChooseForTrack(track, cfg, nil)
	if pr == nil || pr.Text == "" {
		return "", fmt.Errorf("平台没找到匹配度 ≥%d 的歌词", store.CfgInt(cfg, "min_match_score"))
	}
	path, lines, err := SaveLyricWithOptions(track, pr.Text, dryRun, opt)
	if err != nil {
		return "", err
	}
	if !dryRun {
		track["lrc_path"] = path
		track["lrc_name"] = filepath.Base(path)
	}
	return fmt.Sprintf("重新下载歌词 → %s（评分 %.0f，%s，%d 行）", pr.Cand.Source, pr.Score, pr.How, lines), nil
}

// PathMoved 在音频文件真的被改名之后调用，让上层把账本等「按路径索引」的记录跟着改。
// fix 包不直接依赖入库账本，避免把整理这一层的概念塞进修复逻辑。
var PathMoved func(oldPath, newPath string)

func ActRenameAudio(track Obj, issue Obj, dryRun bool) (string, error) {
	// 目标路径、歌词联动与撞名判断全部来自 PlanRenameAction，规划与执行同源。
	pl, err := PlanRenameAction(track, "rename_audio", issue)
	if err != nil {
		return "", err
	}
	if core.Str(pl["status"]) == RenameSkip {
		return "", ErrNoChange
	}
	if core.Str(pl["status"]) == RenameConflict {
		return "", errors.New(core.Str(pl["reason"]))
	}
	p := core.Str(pl["old_path"])
	dest := core.Str(pl["new_path"])
	expected := filepath.Base(dest)
	curLrc := core.Str(pl["old_lrc"])
	newLrc := core.Str(pl["new_lrc"])
	moveLrc, _ := pl["move_lrc"].(bool)
	adoptLrc, _ := pl["adopt_lrc"].(bool)
	if dryRun {
		return "音频重命名 → " + expected + renameSuffix(moveLrc, adoptLrc), nil
	}
	// 与 WriteAudioTagsWithCover 按旧路径加的锁同键：改名和写标签并发时，
	// 对方不会在改名把旧文件名重新写回来，形成一份幽灵副本。
	unlock := store.LockPath(p)
	if err := os.Rename(p, dest); err != nil {
		unlock()
		return "", err
	}
	if moveLrc {
		if err := os.Rename(curLrc, newLrc); err != nil {
			// 音频已经改名成功，歌词改名失败时必须回滚音频，否则 lrc_path 仍指向
			// 已被移走的旧文件，曲目会一直显示缺歌词/原地打转。
			if rbErr := os.Rename(dest, p); rbErr != nil {
				unlock()
				return "", fmt.Errorf("歌词改名失败（%v），音频已改名且回滚失败（%v），请手动检查", err, rbErr)
			}
			unlock()
			return "", fmt.Errorf("歌词改名失败，已回滚音频：%v", err)
		}
	}
	if moveLrc || adoptLrc {
		track["lrc_path"] = newLrc
		track["lrc_name"] = filepath.Base(newLrc)
		track["edited_at"] = time.Now().Unix()
	}
	oldID := core.Str(track["id"])
	track["prev_id"] = oldID
	track["path"] = dest
	track["name"] = filepath.Base(dest)
	// 曲目主键 = 路径哈希，必须一起换：只改 path 不改 id，下一次增量扫描会
	// 按新路径生成新记录、把旧 id 当删除，人工标记/核对结论/歌词路径全部丢失；
	// 与扫描并发时还会同一路径两条记录（重复展示、重复批量处理）。
	track["id"] = scan.TrackID(dest)
	track["edited_at"] = time.Now().Unix()
	// 路径变了，任何按旧路径索引的记录（入库账本）都要跟着改，
	// 否则撤销会指向一个已经不存在的文件。
	if PathMoved != nil {
		PathMoved(p, dest)
	}
	unlock()
	return "音频重命名 → " + expected + renameSuffix(moveLrc, adoptLrc), nil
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

func ActFixTags(track Obj, issue Obj, dryRun bool) (string, error) {
	extra := scan.GetExtra(issue)
	field := core.Str(extra["field"])
	if field != "artist" && field != "album" {
		return "", errors.New("缺少可写入的标签字段")
	}
	if b, _ := track["tag_writable"].(bool); !b {
		return "", fmt.Errorf("当前格式（%s）暂不支持写标签", filepath.Ext(core.Str(track["name"])))
	}
	// 真实标签只认平台刮削/手动选版本得到的专辑元数据，绝不用文件夹名覆盖。
	// 文件夹名只是用户整理目录时起的名字，未必等于官方歌手/专辑名。
	albumID := core.Str(extra["album_id"])
	if albumID == "" {
		albumID = core.Str(track["album_id"])
	}
	meta := match.AlbumMetaFor(albummeta.LoadAlbumMeta(), albumID)
	expected := ""
	if field == "artist" {
		expected = strings.TrimSpace(core.Str(meta["artist"]))
	} else {
		expected = strings.TrimSpace(core.Str(meta["name"]))
	}
	if expected == "" {
		return "", errors.New("这张专辑还没有平台刮削的真实标签，请先点「刮削标签与封面」或手动选择专辑版本")
	}
	cur := core.Str(extra["current"])
	if cur == "" {
		if field == "artist" {
			cur = core.Str(track["artist"])
		} else {
			cur = core.Str(track["album"])
		}
	}
	if dryRun {
		return fmt.Sprintf("预检：将按平台真实标签把 %s「%s」→「%s」", field, cur, expected), nil
	}
	if cur == expected {
		return "", ErrNoChange
	}
	updates := map[string]string{field: expected}
	if err := media.WriteAudioTags(core.Str(track["path"]), updates, nil, false); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s 按平台真实标签 → %s", field, expected), nil
}

func inlineCapable(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".flac" || ext == ".mp3" || ext == ".wav" || ext == ".ape" || ext == ".dsf"
}

func ActWriteInline(track Obj, issue Obj, dryRun bool) (string, error) {
	p := core.Str(track["path"])
	lp := core.Str(track["lrc_path"])
	if st, err := os.Stat(lp); err != nil || st.IsDir() {
		return "", errors.New("没有可写回的外挂 .lrc")
	}
	if !inlineCapable(p) {
		return "", fmt.Errorf("当前格式（%s）暂不支持写内嵌歌词，可用「导出内嵌歌词为 .lrc」反向同步", strings.ToLower(filepath.Ext(p)))
	}
	text, _, err := ReadLrcText(lp)
	if err != nil {
		return "", err
	}
	text = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")) + "\n"
	overwrite := false
	if b, _ := issue["overwrite"].(bool); b {
		overwrite = true
	}
	if b, _ := scan.GetExtra(issue)["overwrite"].(bool); b {
		overwrite = true
	}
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
	track["edited_at"] = time.Now().Unix()
	return fmt.Sprintf("内嵌歌词已统一为一份 LYRICS（%d 行，其它歌词字段已清掉）", strings.Count(text, "\n")), nil
}

func ActExportInline(track Obj, issue Obj, dryRun bool) (string, error) {
	p := core.Str(track["path"])
	audio, err := media.ReadAudio(p)
	if err != nil || len(audio.Lyrics) == 0 {
		return "", errors.New("音频里没有内嵌歌词")
	}
	inline := audio.Lyrics[0]
	text := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(inline.Text, "\r\n", "\n"), "\r", "\n")) + "\n"
	dest := filepath.Join(filepath.Dir(p), strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))+".lrc")
	exists := false
	if _, err := os.Stat(dest); err == nil {
		exists = true
	}
	overwrite := false
	if b, _ := issue["overwrite"].(bool); b {
		overwrite = true
	}
	if b, _ := scan.GetExtra(issue)["overwrite"].(bool); b {
		overwrite = true
	}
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
	if err := WriteTextLocked(dest, text); err != nil {
		return "", err
	}
	track["lrc_path"] = dest
	track["lrc_name"] = filepath.Base(dest)
	track["edited_at"] = time.Now().Unix()
	suffix := ""
	if exists {
		suffix = "，已覆盖原文件"
	}
	return fmt.Sprintf("已导出内嵌歌词 → %s（%d 行%s）", filepath.Base(dest), strings.Count(text, "\n"), suffix), nil
}

func RunActionWithOptions(track Obj, action string, issue Obj, dryRun bool, opt core.LyricWriteOptions) (string, error) {
	if issue == nil {
		issue = Obj{}
	}
	msg, err := runAction(track, action, issue, dryRun, opt)
	// 预检模式下，动作返回的文案可能仍写成"已同步/已改名"，让用户误以为文件已改动。
	// 统一标注未写入；已经自带"预检"字样的动作不重复加。ErrNoChange 原样透传，
	// 由调用方计入 skipped。
	if dryRun && err == nil && msg != "" && !strings.Contains(msg, "预检") {
		msg = "预检（未写入）：" + msg
	}
	return msg, err
}

func runAction(track Obj, action string, issue Obj, dryRun bool, opt core.LyricWriteOptions) (string, error) {
	switch action {
	case "convert_encoding":
		return ActConvertEncoding(track, issue, dryRun)
	case "repair_timeline":
		return ActRepairTimeline(track, issue, dryRun)
	case "merge_bilingual":
		return ActMergeBilingual(track, issue, dryRun, opt.Bi)
	case "to_simplified":
		return ActZhConvert(track, dryRun, false)
	case "to_traditional":
		return ActZhConvert(track, dryRun, true)
	case "adopt_lrc":
		return ActAdoptLrc(track, issue, dryRun)
	case "rename_lrc":
		return ActRenameLrc(track, issue, dryRun)
	case "adopt_named_lrc":
		return ActAdoptNamedLrc(track, issue, dryRun)
	case "fix_lrc_meta":
		return ActFixLrcMeta(track, issue, dryRun)
	case "replace_lyric":
		return ActReplaceLyric(track, issue, dryRun, opt)
	case "rename_audio":
		return ActRenameAudio(track, issue, dryRun)
	case "fix_tags":
		return ActFixTags(track, issue, dryRun)
	case "write_inline_lyrics":
		return ActWriteInline(track, issue, dryRun)
	case "export_inline_lyrics":
		return ActExportInline(track, issue, dryRun)
	}
	return "", errors.New("未知动作：" + action)
}

var CodeActions = map[string]string{
	"encoding_bad":       "convert_encoding",
	"timeline_invalid":   "repair_timeline",
	"filename_mismatch":  "rename_lrc",
	"tag_mismatch":       "fix_lrc_meta",
	"lrc_orphan":         "adopt_lrc",
	"lrc_no_title":       "fix_lrc_meta",
	"lrc_meta_missing":   "fix_lrc_meta",
	"bilingual_unmerged": "merge_bilingual",
	"lyric_duplicated":   "merge_bilingual",
	"traditional_text":   "to_simplified",
	"lrc_wrong":          "replace_lyric",
}

var ActionLabels = map[string]string{
	"convert_encoding":     "编码转 UTF-8",
	"repair_timeline":      "修复时间轴",
	"rename_lrc":           "重命名歌词",
	"adopt_named_lrc":      "改用同名歌词",
	"adopt_lrc":            "歌词改名配对",
	"fix_lrc_meta":         "补歌名/同步抬头",
	"merge_bilingual":      "双语整理（英文上/中文下）",
	"to_simplified":        "繁体转简体",
	"to_traditional":       "简体转繁体",
	"rename_audio":         "重命名音频",
	"fix_tags":             "修正音频标签",
	"download_lyric":       "下载歌词",
	"replace_lyric":        "重下歌词",
	"write_inline_lyrics":  "写回音频内嵌",
	"export_inline_lyrics": "内嵌导出同名 lrc",
}
