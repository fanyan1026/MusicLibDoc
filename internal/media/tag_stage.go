package media

// 标签写入的单事务 staging：所有预处理和库写入都发生在这里，
// 原文件只在最后 rename 时替换，避免 MP3 歌词预清理等步骤留下半写状态。

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"github.com/fanyan1026/MusicLibDoc/internal/tagio"
)

// forceStageCopy 读 MUSICLIB_TAG_STAGE_COPY：设为 1/true/yes 时 staging 强制整份复制，
// 不再用硬链接。给“不放心共享 inode”的大盘或网络盘用，代价是每次写标签多复制一遍。
func forceStageCopy() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(envkeys.MusicLibTagStageCopy))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// stageExt 返回可安全拼进 CreateTemp 模板的扩展名。
// CreateTemp 把模板里最后一个 "*" 换成随机串：扩展名若自带 "*"（如 ".mp*3"），
// 随机串会落进扩展名，文件头识别直接失败、该曲目永远写不进标签。
func stageExt(ext string) string {
	if len(ext) < 2 || len(ext) > 9 {
		return ""
	}
	for _, r := range ext[1:] {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
		if !ok {
			return ""
		}
	}
	return ext
}

// stageAudioFile 在目标同目录创建 staging。优先硬链接，零拷贝且共享原 inode；
// 文件系统不支持硬链接时退化为复制。临时文件名保留原扩展名，保证库和 ReadAudio
// 仍按扩展名/文件头正确识别。
func stageAudioFile(path string) (string, func(), error) {
	dir := filepath.Dir(path)
	// 标签写入目录也按目录节流做同目录懒清理，覆盖没有歌词写入、等不到 TxWrite 的目录。
	store.MaybeSweepStaleWriteTemps(dir)
	ext := stageExt(filepath.Ext(path))
	// 硬链接 staging 会继承原文件的旧 ModTime，清扫不能只看它；
	// 文件名里带上创建时间，供 store 的超龄清扫判断。
	template := fmt.Sprintf(".ldtag-t%d-*%s", time.Now().UnixNano(), ext)
	f, err := os.CreateTemp(dir, template)
	if err != nil {
		return "", nil, err
	}
	staging := f.Name()
	if err := f.Close(); err != nil {
		_ = os.Remove(staging)
		return "", nil, fmt.Errorf("关闭 staging 失败：%w（残留 %s）", err, staging)
	}
	// CreateTemp 已占用名字；先移除再硬链接，避免 link 命中已存在的空文件。
	if err := os.Remove(staging); err != nil {
		// 删不掉就留下一个空隐藏文件：把路径带进错误，方便人工清理，
		// 也避免调用方在日志里只看到 “permission denied” 不知道删哪个。
		return "", nil, fmt.Errorf("清理 staging 占位文件 %s 失败：%w", staging, err)
	}
	if !forceStageCopy() && linkCount(path) == 1 {
		if err := os.Link(path, staging); err == nil {
			cleanup := func() { _ = os.Remove(staging) }
			return staging, cleanup, nil
		}
	}
	if err := copyAudioFile(path, staging); err != nil {
		_ = os.Remove(staging)
		return "", nil, fmt.Errorf("复制 staging 失败：%w（残留 %s）", err, staging)
	}
	cleanup := func() { _ = os.Remove(staging) }
	return staging, cleanup, nil
}

// stagingShareState 报告 staging 与原文件是否仍指向同一份数据，以及判定是否可靠。
// 判定失败时 known=false，由不同调用方决定失败关闭还是仅记录日志。
func stagingShareState(staging, original string) (shared, known bool) {
	a, err := os.Stat(staging) // #nosec G304 -- staging 为本次写入的临时文件
	if err != nil {
		return false, false
	}
	b, err := os.Stat(original) // #nosec G304 -- original 为已校验的真实音频路径
	if err != nil {
		return false, false
	}
	return os.SameFile(a, b), true
}

// stagingSharesOriginal 报告 staging 与原文件是否仍指向同一份数据。
// 硬链接 staging 在“库改写”之前与原文件同 inode；万一某个写入实现改成原地写，
// staging 就还是那份原件——此时 rename 提交等于把被污染的数据当成结果。
// 提交前必须用本函数确认 staging 已经独立；无法判定时按共享处理（失败关闭）。
func stagingSharesOriginal(staging, original string) bool {
	shared, known := stagingShareState(staging, original)
	return !known || shared
}

func copyAudioFile(srcPath, dstPath string) error {
	src, err := os.Open(srcPath) // #nosec G304 -- srcPath 为已解析的真实音频路径，调用方已做音乐根目录校验
	if err != nil {
		return err
	}
	defer src.Close()
	mode := os.FileMode(0o644)
	if st, err := src.Stat(); err == nil {
		mode = st.Mode().Perm()
	}
	dst, err := os.OpenFile(dstPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode) // #nosec G304 -- dstPath 由 CreateTemp 生成，位于目标同目录
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		_ = os.Remove(dstPath)
		return err
	}
	if err := dst.Close(); err != nil {
		_ = os.Remove(dstPath)
		return err
	}
	return nil
}

// verifyStagedTags 在 rename 前回读 staging：
//  1. 库写路径必须能被库重新解析，防止写坏容器；
//  2. 回退修复路径只要求项目 ReadAudio 能读出音频（最小容器本身就不被库接受）；
//  3. 回读字段值：核心文本字段必须与 plan 一致，歌词必须只有写入的那一份，
//     清除歌词时不能残留任何别名，避免「容器能解析但内容没写进去」照样提交。
func verifyStagedTags(path string, plan tagPlan, libraryUsed bool) error {
	if libraryUsed {
		if err := tagio.Validate(path); err != nil {
			return fmt.Errorf("回读写入后的标签失败: %w", err)
		}
	}
	info, err := ReadAudio(path)
	if err != nil {
		return fmt.Errorf("回读写入后的音频失败: %w", err)
	}
	return verifyTagReadback(info, plan)
}

// readbackCoreField 取各格式都有稳定读取口径的核心字段。其它字段（歌词/封面/
// 自定义字段）不在这里校验，避免把容器格式差异误判成写失败。
func readbackCoreField(info *AudioInfo, key string) (string, bool) {
	switch key {
	case "title":
		return info.Title, true
	case "artist":
		return info.Artist, true
	case "album":
		return info.Album, true
	case "albumartist":
		return info.AlbumArtist, true
	case "track":
		return info.Track, true
	case "disc":
		return info.Disc, true
	case "year":
		return info.Year, true
	case "genre":
		return info.Genre, true
	default:
		return "", false
	}
}

// tagTrackDiscCleared 判断清空曲号/碟号后回读的占位值（空串、0、0/0 等）是否等价于未设置。
func tagTrackDiscCleared(raw string) bool {
	for _, part := range strings.Split(strings.TrimSpace(raw), "/") {
		if strings.Trim(strings.TrimSpace(part), "0") != "" {
			return false
		}
	}
	return true
}

// verifyTagReadback 比对回读值与写入计划。只检查各格式都有稳定读取口径的
// 核心字段与歌词，避免把容器自身的格式差异误判成写失败。
func verifyTagReadback(info *AudioInfo, plan tagPlan) error {
	if info == nil {
		return fmt.Errorf("回读音频结果为空")
	}
	checkField := func(key, want, got string) error {
		if strings.TrimSpace(got) != strings.TrimSpace(want) {
			return fmt.Errorf("回读字段 %s 与写入不一致：写入 %q，回读 %q", key, want, got)
		}
		return nil
	}
	for key, want := range plan.updates {
		got, ok := readbackCoreField(info, key)
		if !ok {
			continue
		}
		if (key == "track" || key == "disc") && tagTrackDiscMatches(want, got) {
			continue
		}
		if err := checkField(key, want, got); err != nil {
			return err
		}
	}
	for _, key := range plan.clear {
		got, ok := readbackCoreField(info, key)
		if !ok {
			continue
		}
		trimmed := strings.TrimSpace(got)
		if trimmed == "" {
			continue
		}
		if (key == "track" || key == "disc") && tagTrackDiscCleared(trimmed) {
			continue
		}
		return fmt.Errorf("回读字段 %s 未清空：仍为 %q", key, got)
	}
	nonEmpty := 0
	wantLyrics := ""
	if plan.lyrics != nil {
		wantLyrics = strings.TrimSpace(*plan.lyrics)
	}
	foundLyrics := false
	for _, lyric := range info.Lyrics {
		if strings.TrimSpace(lyric.Text) == "" {
			continue
		}
		nonEmpty++
		if wantLyrics != "" && strings.TrimSpace(lyric.Text) == wantLyrics {
			foundLyrics = true
		}
	}
	if wantLyrics != "" {
		if !foundLyrics {
			return fmt.Errorf("回读歌词与写入内容不一致：未找到写入的歌词")
		}
		if nonEmpty != 1 {
			return fmt.Errorf("回读发现 %d 份歌词，应只保留写入的一份", nonEmpty)
		}
	} else if plan.clearLyricLike && nonEmpty != 0 {
		return fmt.Errorf("回读发现歌词未清理干净：仍有 %d 份", nonEmpty)
	}
	return nil
}

// sourceChanged 检查原文件在 staging 处理期间是否被其它进程替换或修改。
// 与库自身的 SameFile/Size/ModTime/Mode 检查保持一致。
func sourceChanged(path string, before os.FileInfo) (bool, error) {
	after, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	if !os.SameFile(before, after) {
		return true, nil
	}
	if before.Size() != after.Size() ||
		!before.ModTime().Equal(after.ModTime()) ||
		before.Mode() != after.Mode() {
		return true, nil
	}
	return false, nil
}

// stripMP3LyricFrames 只清理旧歌词帧（USLT/SYLT/歌词类 TXXX），不写标题/歌手。
// 之后由 hanxi/tag 负责写入唯一的新歌词，避免旧路径和新路径各写一份。
func stripMP3LyricFrames(path string) error {
	return RewriteMP3(path, nil, nil, true, nil)
}
