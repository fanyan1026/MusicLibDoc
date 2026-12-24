package organize

// 落位中间态命名与源文件快照复核：防止超长临时名以及提交后删源时的 TOCTOU。

import (
	"os"
	"path/filepath"
	"strings"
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
