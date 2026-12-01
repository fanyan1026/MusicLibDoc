package main

// 修复动作：与 Python 版 13 个动作一一对应。
// 写文件前一律先备份、再原子替换；写音频标签时「只留一份 LYRICS」的规则在这里落地。

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// pathLocks 之前用 sync.Map 只增不删：长跑服务每写一个新文件就永久留一把锁，
// 曲库上万首时内存会缓慢膨胀。改成带引用计数的普通 map，最后一个使用者
// 释放后立刻删除条目。
type pathLockEntry struct {
	mu   sync.Mutex
	refs int
}

var (
	pathLocksMu sync.Mutex
	pathLocks   = map[string]*pathLockEntry{}
)

// normalizeLockKey 把路径统一成「绝对 + 解析软链 + Windows 大小写归一」的锁键。
// 只影响锁的 key，不改变实际写入路径；否则同一文件经软链或大小写不同的路径
// 并发写入会拿到两把不同的锁，互相覆盖。
func normalizeLockKey(path string) string {
	key, err := filepath.Abs(path)
	if err != nil {
		key = filepath.Clean(path)
	}
	if resolved, err := filepath.EvalSymlinks(key); err == nil {
		key = resolved
	} else if resolvedDir, err := filepath.EvalSymlinks(filepath.Dir(key)); err == nil {
		// 新建 .lrc 时目标还不存在，EvalSymlinks 会失败；至少解析父目录的软链。
		key = filepath.Join(resolvedDir, filepath.Base(key))
	}
	if runtime.GOOS == "windows" {
		key = strings.ToLower(key)
	}
	return key
}

func lockPath(path string) func() {
	key := normalizeLockKey(path)
	pathLocksMu.Lock()
	e := pathLocks[key]
	if e == nil {
		e = &pathLockEntry{}
		pathLocks[key] = e
	}
	e.refs++
	pathLocksMu.Unlock()

	e.mu.Lock()
	return func() {
		e.mu.Unlock()
		pathLocksMu.Lock()
		e.refs--
		if e.refs == 0 {
			delete(pathLocks, key)
		}
		pathLocksMu.Unlock()
	}
}

// mustBackup 在改写文件前先备份。备份失败必须中止写入，否则会出现
// 「用户以为有备份、实际已被覆盖且无法恢复」的数据丢失。目标文件不存在
// （新建场景）时无需备份。
func mustBackup(path, backupDir string) error {
	if backupDir == "" {
		return nil
	}
	if _, err := os.Stat(path); err != nil {
		return nil
	}
	if _, err := backupFile(path, backupDir); err != nil {
		return fmt.Errorf("备份失败，已中止写入 %s：%w", filepath.Base(path), err)
	}
	return nil
}

func writeTextWithBackup(path, text string, backupDir string) error {
	if err := mustBackup(path, backupDir); err != nil {
		return err
	}
	return atomicWrite(path, text)
}

func readLrcText(path string) (string, string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", "", err
	}
	info := detectEncoding(raw)
	return info.Text, info.Encoding, nil
}

// ---------------- 各动作 ----------------

func actConvertEncoding(track Obj, issue Obj, dryRun bool, backupDir string) (string, error) {
	p := str(track["lrc_path"])
	if _, err := os.Stat(p); err != nil {
		return "", errors.New("歌词文件不存在")
	}
	text, enc, err := readLrcText(p)
	if err != nil {
		return "", err
	}
	text = normalizeText(text)
	if !dryRun {
		if err := writeTextWithBackup(p, text, backupDir); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("编码 %s → UTF-8，%d 行", enc, len(strings.Split(strings.TrimSpace(text), "\n"))), nil
}

func actRepairTimeline(track Obj, issue Obj, dryRun bool, backupDir string) (string, error) {
	p := str(track["lrc_path"])
	text, _, err := readLrcText(p)
	if err != nil {
		return "", err
	}
	parsed := parseText(text)
	if !parsed.HasTimeline {
		return "", errors.New("没有时间轴，无法清理，建议重新下载")
	}
	before := len(parsed.Entries)
	out := cleanTimeline(parsed, numOr(track["duration"], 0))
	if !dryRun {
		if err := writeTextWithBackup(p, out, backupDir); err != nil {
			return "", err
		}
	}
	after := len(parseText(out).Entries)
	return fmt.Sprintf("时间轴清理：%d → %d 行", before, after), nil
}

func actMergeBilingual(track Obj, issue Obj, dryRun bool, backupDir string, mode string) (string, error) {
	p := str(track["lrc_path"])
	if st, err := os.Stat(p); err != nil || st.IsDir() {
		return "", errors.New("没有可整理的歌词文件")
	}
	text, _, err := readLrcText(p)
	if err != nil {
		return "", err
	}
	parsed := parseText(normalizeText(text))
	out, changed := standardizeBilingualMode(parsed, bilingualGap, mode)
	if changed == 0 {
		return "双语已于所选形态，无需整理", nil
	}
	if !dryRun {
		if err := writeTextWithBackup(p, out, backupDir); err != nil {
			return "", err
		}
	}
	dups := len(duplicateLines(parsed.Entries, dupTsTol))
	var bits []string
	if changed-dups > 0 {
		bits = append(bits, fmt.Sprintf("%d 处中英对已整理为「%s」", changed-dups, bilingualModeLabel(mode)))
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

func actZhConvert(track Obj, dryRun bool, backupDir string, toTrad bool) (string, error) {
	p := str(track["lrc_path"])
	if st, err := os.Stat(p); err != nil || st.IsDir() {
		return "", errors.New("没有可转换的歌词文件")
	}
	text, _, err := readLrcText(p)
	if err != nil {
		return "", err
	}
	text = normalizeText(text)
	var conv string
	if toTrad {
		conv = toTraditional(text)
	} else {
		conv = toSimplified(text)
	}
	n := 0
	a := []rune(text)
	b := []rune(conv)
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			n++
		}
	}
	if n == 0 {
		if toTrad {
			return "已经是繁体，无需转换", nil
		}
		return "没有需要转换的繁体字", nil
	}
	if !dryRun {
		if err := writeTextWithBackup(p, conv, backupDir); err != nil {
			return "", err
		}
	}
	name := "繁转简"
	if toTrad {
		name = "简转繁"
	}
	msg := fmt.Sprintf("%s：%d 个字符", name, n)
	if dryRun {
		msg += "（预检，未写入）"
	} else {
		msg += "，已写回 UTF-8"
	}
	return msg, nil
}

func actAdoptLrc(track Obj, issue Obj, dryRun bool, backupDir string) (string, error) {
	guess := str(getExtra(issue)["guess_lrc"])
	if guess == "" {
		return "", errors.New("没有找到疑似同名的孤立歌词")
	}
	if _, err := os.Stat(guess); err != nil {
		return "", errors.New("疑似歌词文件已不存在：" + filepath.Base(guess))
	}
	audioStem := strings.TrimSuffix(str(track["path"]), filepath.Ext(str(track["path"])))
	dest := audioStem + ".lrc"
	if absEqual(dest, guess) {
		return "已是同名歌词，无需改名", nil
	}
	if _, err := os.Stat(dest); err == nil {
		return "", errors.New("目标文件已存在：" + filepath.Base(dest))
	}
	if !dryRun {
		if err := os.Rename(guess, dest); err != nil {
			return "", err
		}
		track["lrc_path"] = dest
		track["lrc_name"] = filepath.Base(dest)
		track["edited_at"] = time.Now().Unix()
	}
	return fmt.Sprintf("歌词改名 → %s（由 %s 配对）", filepath.Base(dest), filepath.Base(guess)), nil
}

func absEqual(a, b string) bool {
	pa, _ := filepath.Abs(a)
	pb, _ := filepath.Abs(b)
	return strings.EqualFold(pa, pb)
}

func actRenameLrc(track Obj, issue Obj, dryRun bool, backupDir string) (string, error) {
	p := str(track["lrc_path"])
	expected := str(getExtra(issue)["expected_name"])
	if expected == "" {
		title := str(track["title"])
		if title == "" {
			return "", errors.New("缺少标题，无法计算目标文件名")
		}
		if artist := str(track["artist"]); artist != "" {
			expected = safeFilename(artist+" - "+title) + ".lrc"
		} else {
			expected = safeFilename(title) + ".lrc"
		}
	}
	dest := filepath.Join(filepath.Dir(p), expected)
	if absEqual(dest, p) {
		return "文件名已符合规范", nil
	}
	if _, err := os.Stat(dest); err == nil {
		// 目标文件已存在时不再直接报错：同目录里可能已经有按标签规范命名的
		// 歌词（另一个版本/之前刮削留下的），直接改用即可，原文件保留不删除。
		return actAdoptNamedLrc(track, Obj{"extra": Obj{"target_lrc": dest}}, dryRun)
	}
	if !dryRun {
		if err := mustBackup(p, backupDir); err != nil {
			return "", err
		}
		if err := os.Rename(p, dest); err != nil {
			return "", err
		}
		track["lrc_path"] = dest
		track["lrc_name"] = filepath.Base(dest)
		track["edited_at"] = time.Now().Unix()
	}
	return fmt.Sprintf("歌词改名 → %s（由 %s 改名）", expected, filepath.Base(p)), nil
}

// actAdoptNamedLrc 把曲目指向同目录里已存在的规范命名歌词，不移动、不覆盖任何文件。
// 用于“文件名不符”但目标 .lrc 已经存在的情况：此时再做 os.Rename 只会撞名失败。
func actAdoptNamedLrc(track Obj, issue Obj, dryRun bool) (string, error) {
	target := str(getExtra(issue)["target_lrc"])
	if target == "" {
		return "", errors.New("没有找到可改用的规范歌词")
	}
	if _, err := os.Stat(target); err != nil {
		return "", errors.New("规范歌词已不存在：" + filepath.Base(target))
	}
	if !dryRun {
		track["lrc_path"] = target
		track["lrc_name"] = filepath.Base(target)
		track["edited_at"] = time.Now().Unix()
	}
	return fmt.Sprintf("改用同名歌词「%s」（原文件保留）", filepath.Base(target)), nil
}

func actFixLrcMeta(track Obj, issue Obj, dryRun bool, backupDir string) (string, error) {
	p := str(track["lrc_path"])
	text, _, err := readLrcText(p)
	if err != nil {
		return "", err
	}
	text = normalizeText(text)
	var headLines, body []string
	for _, ln := range strings.Split(text, "\n") {
		t := strings.TrimSpace(ln)
		if m := metaTagRe.FindStringSubmatch(t); m != nil {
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
	var newHead []string
	if title := str(track["title"]); title != "" {
		newHead = append(newHead, "[ti:"+title+"]")
	}
	if artist := str(track["artist"]); artist != "" {
		newHead = append(newHead, "[ar:"+artist+"]")
	}
	if album := str(track["album"]); album != "" {
		newHead = append(newHead, "[al:"+album+"]")
	}
	out := strings.TrimSpace(strings.Join(append(append(headLines, newHead...), body...), "\n")) + "\n"
	if !dryRun {
		if err := writeTextWithBackup(p, out, backupDir); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("已同步 LRC 抬头：ti=%s ar=%s al=%s", str(track["title"]), str(track["artist"]), str(track["album"])), nil
}

func saveLyricWithOptions(track Obj, text string, dryRun bool, backupDir string, opt LyricWriteOptions) (string, int, error) {
	text = finalizeLyricText(track, text, opt)
	if !parseText(text).HasTimeline {
		return "", 0, errors.New("候选歌词没有时间轴，已拒绝写入")
	}
	target := str(track["lrc_path"])
	if target == "" {
		stem := strings.TrimSuffix(filepath.Base(str(track["path"])), filepath.Ext(str(track["path"])))
		target = filepath.Join(filepath.Dir(str(track["path"])), stem+".lrc")
	}
	if dirs := parseStringList(loadConfig()["music_dirs"]); !safeInside(target, dirs) || !safeInside(str(track["path"]), dirs) {
		return "", 0, errors.New("歌词目标路径不在音乐目录内，已拒绝写入")
	}
	if !dryRun {
		// 候选保存、自动下载与手动修复可能同时写同一个 .lrc；统一按目标路径
		// 加锁，避免两个写入方 last-wins 把已校对的歌词覆盖掉。
		unlock := lockPath(target)
		defer unlock()
		if err := writeTextWithBackup(target, text, backupDir); err != nil {
			return "", 0, err
		}
		// 记录歌词写入时间，扫描合并据此判断当前库里的路径/签名比扫描快照新。
		track["edited_at"] = time.Now().Unix()
	}
	return target, len(parseText(text).Entries), nil
}

func actReplaceLyric(track Obj, issue Obj, dryRun bool, backupDir string, opt LyricWriteOptions) (string, error) {
	cfg := loadConfig()
	pr := chooseForTrack(track, cfg, nil)
	if pr == nil || pr.Text == "" {
		return "", fmt.Errorf("平台没找到匹配度 ≥%d 的歌词", cfgInt(cfg, "min_match_score"))
	}
	path, lines, err := saveLyricWithOptions(track, pr.Text, dryRun, backupDir, opt)
	if err != nil {
		return "", err
	}
	if !dryRun {
		track["lrc_path"] = path
		track["lrc_name"] = filepath.Base(path)
	}
	return fmt.Sprintf("重新下载歌词 → %s（评分 %.0f，%s，%d 行）", pr.Cand.Source, pr.Score, pr.How, lines), nil
}

func actRenameAudio(track Obj, issue Obj, dryRun bool, backupDir string) (string, error) {
	p := str(track["path"])
	expected := str(getExtra(issue)["expected_name"])
	if expected == "" {
		return "", errors.New("缺少目标文件名")
	}
	dest := filepath.Join(filepath.Dir(p), expected)
	pa, _ := filepath.Abs(dest)
	pb, _ := filepath.Abs(p)
	if pa == pb {
		return "无需重命名", nil
	}
	if _, err := os.Stat(dest); err == nil {
		return "", errors.New("目标文件已存在：" + expected)
	}
	oldStem := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
	newStem := strings.TrimSuffix(expected, filepath.Ext(expected))
	oldLrc := filepath.Join(filepath.Dir(p), oldStem+".lrc")
	newLrc := filepath.Join(filepath.Dir(p), newStem+".lrc")
	moveLrc := false
	if _, err := os.Stat(oldLrc); err == nil {
		if _, err2 := os.Stat(newLrc); err2 != nil {
			moveLrc = true
		}
	}
	if !dryRun {
		if err := mustBackup(p, backupDir); err != nil {
			return "", err
		}
		if moveLrc {
			if err := mustBackup(oldLrc, backupDir); err != nil {
				return "", err
			}
		}
		if err := os.Rename(p, dest); err != nil {
			return "", err
		}
		if moveLrc {
			if err := os.Rename(oldLrc, newLrc); err != nil {
				// 音频已经改名成功，歌词改名失败时必须回滚音频，否则 lrc_path 仍指向
				// 已被移走的旧文件，曲目会一直显示缺歌词/原地打转。
				if rbErr := os.Rename(dest, p); rbErr != nil {
					return "", fmt.Errorf("歌词改名失败（%v），音频已改名且回滚失败（%v），请手动检查", err, rbErr)
				}
				return "", fmt.Errorf("歌词改名失败，已回滚音频：%v", err)
			}
			track["lrc_path"] = newLrc
			track["lrc_name"] = filepath.Base(newLrc)
		}
		track["prev_id"] = track["id"]
		track["path"] = dest
		track["name"] = filepath.Base(dest)
		track["edited_at"] = time.Now().Unix()
	}
	suffix := ""
	if moveLrc {
		suffix = "（歌词同步改名）"
	}
	return "音频重命名 → " + expected + suffix, nil
}

func actFixTags(track Obj, issue Obj, dryRun bool, backupDir string) (string, error) {
	extra := getExtra(issue)
	field := str(extra["field"])
	if field != "artist" && field != "album" {
		return "", errors.New("缺少可写入的标签字段")
	}
	if b, _ := track["tag_writable"].(bool); !b {
		return "", fmt.Errorf("当前格式（%s）暂不支持写标签", filepath.Ext(str(track["name"])))
	}
	// 真实标签只认平台刮削/手动选版本得到的专辑元数据，绝不用文件夹名覆盖。
	// 文件夹名只是用户整理目录时起的名字，未必等于官方歌手/专辑名。
	albumID := str(extra["album_id"])
	if albumID == "" {
		albumID = str(track["album_id"])
	}
	meta := albumMetaFor(loadAlbumMeta(), albumID)
	expected := ""
	if field == "artist" {
		expected = strings.TrimSpace(str(meta["artist"]))
	} else {
		expected = strings.TrimSpace(str(meta["name"]))
	}
	if expected == "" {
		return "", errors.New("这张专辑还没有平台刮削的真实标签，请先点「刮削标签与封面」或手动选择专辑版本")
	}
	cur := str(extra["current"])
	if cur == "" {
		if field == "artist" {
			cur = str(track["artist"])
		} else {
			cur = str(track["album"])
		}
	}
	if dryRun {
		return fmt.Sprintf("预检：将按平台真实标签把 %s「%s」→「%s」", field, cur, expected), nil
	}
	if cur == expected {
		return "标签已是平台真实值「" + expected + "」，无需修改", nil
	}
	if err := mustBackup(str(track["path"]), backupDir); err != nil {
		return "", err
	}
	updates := map[string]string{field: expected}
	if err := writeAudioTags(str(track["path"]), updates, nil, false); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s 按平台真实标签 → %s", field, expected), nil
}

func inlineCapable(path string) bool {
	ext := fileExt(path)
	return ext == ".flac" || ext == ".mp3"
}

func actWriteInline(track Obj, issue Obj, dryRun bool, backupDir string) (string, error) {
	p := str(track["path"])
	lp := str(track["lrc_path"])
	if st, err := os.Stat(lp); err != nil || st.IsDir() {
		return "", errors.New("没有可写回的外挂 .lrc")
	}
	if !inlineCapable(p) {
		return "", fmt.Errorf("当前格式（%s）暂不支持写内嵌歌词，可用「导出内嵌歌词为 .lrc」反向同步", fileExt(p))
	}
	text, _, err := readLrcText(lp)
	if err != nil {
		return "", err
	}
	text = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")) + "\n"
	overwrite := false
	if b, _ := issue["overwrite"].(bool); b {
		overwrite = true
	}
	if b, _ := getExtra(issue)["overwrite"].(bool); b {
		overwrite = true
	}
	if !dryRun && !overwrite {
		return "", errors.New("写入内嵌会替换音频里现有的歌词：需要先确认（overwrite）")
	}
	if dryRun {
		return fmt.Sprintf("预检：将把 %s 的 %d 行歌词写成唯一的 LYRICS（同时清掉其它含 LYRIC 的字段）",
			filepath.Base(lp), strings.Count(text, "\n")), nil
	}
	if err := mustBackup(p, backupDir); err != nil {
		return "", err
	}
	lyricText := text
	if err := writeAudioTags(p, nil, &lyricText, true); err != nil {
		return "", err
	}
	track["edited_at"] = time.Now().Unix()
	return fmt.Sprintf("内嵌歌词已统一为一份 LYRICS（%d 行，其它歌词字段已清掉）", strings.Count(text, "\n")), nil
}

func actExportInline(track Obj, issue Obj, dryRun bool, backupDir string) (string, error) {
	p := str(track["path"])
	audio, err := readAudio(p)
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
	if b, _ := getExtra(issue)["overwrite"].(bool); b {
		overwrite = true
	}
	if exists && !overwrite {
		return "", errors.New("同名 .lrc 已存在：需要勾选确认覆盖（覆盖前会备份原文件）")
	}
	if dryRun {
		suffix := ""
		if exists {
			suffix = "（覆盖已有文件）"
		}
		return fmt.Sprintf("预检：将从内嵌（%s）导出 %d 行到 %s%s", inline.Key,
			strings.Count(text, "\n"), filepath.Base(dest), suffix), nil
	}
	if err := writeTextWithBackup(dest, text, backupDir); err != nil {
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

// ---------------- 标签写回 ----------------

// writeAudioTags 写 FLAC / MP3 标签。updates 为要改的文本字段；lyrics 非 nil 时写内嵌歌词，
// 并清掉所有其它含 LYRIC 的字段（只留一份 LYRICS）。
func writeAudioTags(path string, updates map[string]string, lyrics *string, clearLyricLike bool) error {
	return writeAudioTagsWithCover(path, updates, nil, lyrics, clearLyricLike)
}

func writeAudioTagsWithCover(path string, updates map[string]string, cover []byte, lyrics *string, clearLyricLike bool) error {
	unlock := lockPath(path)
	defer unlock()
	switch fileExt(path) {
	case ".flac":
		return updateFlacTags(path, updates, lyrics, clearLyricLike, cover)
	case ".mp3":
		return updateMp3Tags(path, updates, lyrics, clearLyricLike, cover)
	case ".m4a", ".m4b", ".mp4":
		return updateM4ATags(path, updates, lyrics, clearLyricLike, cover)
	}
	return errors.New("暂不支持写入该格式")
}

func rebuildVorbisBLock(body []byte, updates map[string]string, lyrics *string, clearLyricLike bool) []byte {
	comments := parseVorbis(body)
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
		if clearLyricLike && isLyricField(lk) {
			continue
		}
		keep = append(keep, c)
	}
	out := keep
	order := []string{"title", "artist", "album", "lyrics"}
	for _, k := range order {
		if v, ok := upLower[k]; ok {
			key := strings.ToUpper(k)
			out = append(out, Comment{key, v})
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
		out = append(out, Comment{key, upLower[k]})
	}
	if lyrics != nil {
		out = append(out, Comment{"LYRICS", *lyrics})
	}
	return buildVorbis(out)
}

func updateFlacTags(path string, updates map[string]string, lyrics *string, clearLyricLike bool, cover []byte) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if len(data) < 4 || string(data[:4]) != "fLaC" {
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
		if pos+4 > len(data) {
			return errors.New("FLAC 元数据块损坏")
		}
		h := data[pos : pos+4]
		typ := h[0] & 0x7F
		length := int(h[1])<<16 | int(h[2])<<8 | int(h[3])
		end := pos + 4 + length
		if end > len(data) {
			return errors.New("FLAC 元数据块损坏")
		}
		blocks = append(blocks, block{typ, data[pos+4 : end]})
		last := h[0]&0x80 != 0
		pos = end
		if last {
			audioStart = pos
			break
		}
	}
	if len(cover) > 0 {
		var kept []block
		for _, b := range blocks {
			if b.typ != 6 {
				kept = append(kept, b)
			}
		}
		blocks = kept
		pic := block{6, buildPicture(cover)}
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
	var out []byte
	out = append(out, []byte("fLaC")...)
	for i, b := range blocks {
		t := b.typ
		if i == len(blocks)-1 {
			t |= 0x80
		}
		length := len(b.body)
		out = append(out, t, byte(length>>16), byte(length>>8), byte(length))
		out = append(out, b.body...)
	}
	out = append(out, data[audioStart:]...)
	return writeAtomic(path, out)
}

func updateMp3Tags(path string, updates map[string]string, lyrics *string, clearLyricLike bool, cover []byte) error {
	texts := map[string]string{}
	for k, v := range updates {
		switch k {
		case "title", "artist", "album":
			texts[k] = v
		}
	}
	dropLyric := lyrics != nil || clearLyricLike
	return rewriteMP3(path, texts, lyrics, dropLyric, cover)
}

func runActionWithOptions(track Obj, action string, issue Obj, dryRun bool, backupDir string, opt LyricWriteOptions) (string, error) {
	if issue == nil {
		issue = Obj{}
	}
	switch action {
	case "convert_encoding":
		return actConvertEncoding(track, issue, dryRun, backupDir)
	case "repair_timeline":
		return actRepairTimeline(track, issue, dryRun, backupDir)
	case "merge_bilingual":
		return actMergeBilingual(track, issue, dryRun, backupDir, opt.Bi)
	case "to_simplified":
		return actZhConvert(track, dryRun, backupDir, false)
	case "to_traditional":
		return actZhConvert(track, dryRun, backupDir, true)
	case "adopt_lrc":
		return actAdoptLrc(track, issue, dryRun, backupDir)
	case "rename_lrc":
		return actRenameLrc(track, issue, dryRun, backupDir)
	case "adopt_named_lrc":
		return actAdoptNamedLrc(track, issue, dryRun)
	case "fix_lrc_meta":
		return actFixLrcMeta(track, issue, dryRun, backupDir)
	case "replace_lyric":
		return actReplaceLyric(track, issue, dryRun, backupDir, opt)
	case "rename_audio":
		return actRenameAudio(track, issue, dryRun, backupDir)
	case "fix_tags":
		return actFixTags(track, issue, dryRun, backupDir)
	case "write_inline_lyrics":
		return actWriteInline(track, issue, dryRun, backupDir)
	case "export_inline_lyrics":
		return actExportInline(track, issue, dryRun, backupDir)
	}
	return "", errors.New("未知动作：" + action)
}

var codeActions = map[string]string{
	"encoding_bad":       "convert_encoding",
	"timeline_invalid":   "repair_timeline",
	"filename_mismatch":  "rename_lrc",
	"tag_mismatch":       "fix_lrc_meta",
	"lrc_orphan":         "adopt_lrc",
	"lrc_no_title":       "fix_lrc_meta",
	"bilingual_unmerged": "merge_bilingual",
	"lyric_duplicated":   "merge_bilingual",
	"traditional_text":   "to_simplified",
	"lrc_wrong":          "replace_lyric",
}

var actionLabels = map[string]string{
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

var _ = binary.BigEndian
var _ = time.Now
