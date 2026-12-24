package organize

// 落位中间态命名与源文件快照复核：防止超长临时名以及提交后删源时的 TOCTOU。

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/storage"
)

// reservePartPath 占一个唯一的中间态**名字**：同目录、隐藏、保留扩展名。
// 返回时该路径并不存在（CreateTemp 建好随即删除），交给 copyFileWithMode 独占创建，
// 并发写入同一目标时不会互相删掉对方的半成品。
// 注意和 cue.uniquePartTempFile 的区别：那边返回的是已经建好的临时文件。
const maxPartBaseBytes = 230 // 留足 ".<stem>.<rand>.mldtmp<ext>" 的固定前后缀

// tempNameParts 把目标文件名裁到中间态临时名预算内，返回 (stem, ext)。
// 正常规划路径经 SafeName 已截到 180 字节，这里主要兜住用户手动传入的超长目标路径。
func tempNameParts(dst string) (string, string) {
	ext := filepath.Ext(dst)
	stem := strings.TrimSuffix(filepath.Base(dst), ext)
	if len(ext) > 20 {
		// 正常音频/歌词/封面扩展名都远短于 20；异常长扩展名不能挤掉临时名预算。
		stem, ext = filepath.Base(dst), ""
	}
	if budget := maxPartBaseBytes - len(ext); len(stem) > budget {
		stem = strings.TrimRight(truncateBytes(stem, budget), " .")
	}
	if stem == "" {
		stem = "f"
	}
	return stem, ext
}

func reservePartPath(dst string) (string, error) {
	stem, ext := tempNameParts(dst)
	f, err := os.CreateTemp(filepath.Dir(dst), "."+stem+".*.mldtmp"+ext)
	if err != nil {
		return "", err
	}
	name := f.Name()
	if cerr := f.Close(); cerr != nil {
		_ = os.Remove(name)
		return "", cerr
	}
	// 只借 CreateTemp 拿一个唯一名字，文件随后由 copyFileWithMode 以独占方式创建。
	_ = os.Remove(name)
	return name, nil
}

// sameSourceSnapshot 比较同一源文件的两个快照：inode 身份、大小、mtime 都要一致。
func sameSourceSnapshot(want, got os.FileInfo) bool {
	return os.SameFile(want, got) &&
		got.Size() == want.Size() &&
		got.ModTime().Equal(want.ModTime())
}

// sourceStillOriginal 按路径重新 stat 源文件，确认它仍是开始时那个文件且未被改写。
// 返回的 error 为原始 stat 错误（例如源已被外部移走时是 fs.ErrNotExist）。
func sourceStillOriginal(src string, want os.FileInfo) (bool, error) {
	now, err := os.Stat(src)
	if err != nil {
		return false, err
	}
	return sameSourceSnapshot(want, now), nil
}

// snapshotLyric 在复制/落位前记录源歌词快照；只有普通文件才纳入删除保护，
// 源歌词不存在或不是普通文件时删除阶段一律保守保留。
func (r *execRun) snapshotLyric() {
	if r.it.Lyric == "" {
		return
	}
	if fi, err := os.Lstat(r.it.Lyric); err == nil && fi.Mode().IsRegular() {
		r.lyricBefore = fi
	}
}

// targetStillOriginal 复核覆盖目标在规划之后没有被替换或修改。
func (r *execRun) targetStillOriginal() (bool, error) {
	cur, err := os.Stat(r.it.Dst)
	if err != nil {
		return false, err
	}
	return sameSourceSnapshot(r.targetBefore, cur), nil
}

// deleteSourceLyric 在音频已删除后清理源歌词；歌词是整张专辑只属于当前曲目的随行
// 文件，但删除前必须复核快照，避免误删外部新写入或替换过的歌词。
func (r *execRun) deleteSourceLyric(audioRemoved bool) {
	// 来源音频未删掉时不能单独删歌词源，否则源音频还在、歌词却没了，形成半清理。
	if !audioRemoved {
		name := filepath.Base(r.it.Lyric)
		r.out.AddNote("organize_lyric_source_kept", "源音频未删除，源歌词已保留："+name, model.NoteParams{"name": name})
		return
	}
	if r.lyricBefore == nil {
		return
	}
	now, err := os.Lstat(r.it.Lyric)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			detail := storage.DescribeFSAccessError(err, filepath.Dir(r.it.Lyric), true)
			r.out.AddNote("organize_lyric_source_check_failed", "已落位，但无法确认源歌词状态，已保留当前源歌词："+detail, model.NoteParams{"detail": detail})
		}
		return
	}
	if !sameSourceSnapshot(r.lyricBefore, now) {
		r.out.AddNote("organize_lyric_source_changed_kept", "已落位，但源歌词在提交后已被修改或替换，已保留当前源歌词", nil)
		return
	}
	if err := os.Remove(r.it.Lyric); err != nil && !errors.Is(err, fs.ErrNotExist) {
		detail := storage.DescribeFSAccessError(err, filepath.Dir(r.it.Lyric), true)
		r.out.AddNote("organize_lyric_delete_failed", "已落位，但删除源歌词失败："+detail, model.NoteParams{"detail": detail})
	}
}
