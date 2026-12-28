package cue

// 分轨完成标记（doneMark）：续切时用来判断同名输出是否真是本 cue 上次切出来的。
// 标记文件隐藏（.名.mlddone），不被音频收集器当成曲目；单独成文件避免 split.go
// 超过单文件行数门禁。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
)

// doneMark 记录源整轨与时间轴指纹，外加这一轨实际写入的标签指纹。
type doneMark struct {
	Src   string  `json:"src"`
	Size  int64   `json:"size"`
	Mod   int64   `json:"mod"`
	Start float64 `json:"start"`
	Dur   float64 `json:"dur"`
	// Tags 是写出标签的指纹（TITLE/PERFORMER/ALBUM/DATE/GENRE）：只改了 cue
	// 的标签、源音频与时间轴没动时，旧标记必须失配才会重切，否则跳过的是
	// 带旧标签的文件。老版本标记没有这个字段，会失配一次、保守重切。
	Tags string `json:"tags"`
}

// tagFingerprint 用 0x1f 拼接这一轨会写进文件的全部标签值。
func (r *splitRun) tagFingerprint(t Track) string {
	return strings.Join([]string{t.Title, t.Artist, r.sh.Album, r.sh.Artist, r.sh.Date, r.sh.Genre}, "\x1f")
}

func doneMarkPath(dst string) string {
	return filepath.Join(filepath.Dir(dst), "."+filepath.Base(dst)+".mlddone")
}

func (r *splitRun) writeDoneMark(dst, audio string, t Track, dur float64) error {
	fi, err := os.Stat(audio)
	if err != nil {
		return err
	}
	m := doneMark{Src: filepath.Base(audio), Size: fi.Size(), Mod: fi.ModTime().UnixNano(),
		Start: t.Start, Dur: dur, Tags: r.tagFingerprint(t)}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	mp := doneMarkPath(dst)
	// 临时名用 CreateTemp 唯一化：同一输出目录被两个切分任务同时写时，
	// 固定的 ".tmp" 会互相截断，最后 rename 出去的可能是半份 JSON。
	f, err := os.CreateTemp(filepath.Dir(mp), ".mlddone-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := atomicfs.RenameRetry(tmp, mp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// resumeHit 续切下同名输出是否可直接跳过：必须有匹配完成标记，源文件指纹与
// 时间轴一致。缺标记/指纹不符都按冲突处理，交回 commit 先备份再重切。
func (r *splitRun) resumeHit(dst, name string, i int, audio string, t Track, dur float64) bool {
	if !r.opt.Resume {
		return false
	}
	st, serr := os.Stat(dst)
	if serr != nil {
		return false
	}
	// 同名目标是目录：不能把它当已切好的文件跳过，交回 commit 拒绝并报错。
	if st.IsDir() {
		return false
	}
	b, err := os.ReadFile(doneMarkPath(dst))
	if err != nil {
		return false
	}
	var m doneMark
	if json.Unmarshal(b, &m) != nil {
		return false
	}
	fi, err := os.Stat(audio)
	if err != nil {
		return false
	}
	if m.Src != filepath.Base(audio) || m.Size != fi.Size() || m.Mod != fi.ModTime().UnixNano() ||
		m.Start != t.Start || m.Dur != dur || m.Tags != r.tagFingerprint(t) {
		return false
	}
	r.out = append(r.out, dst)
	r.noteProgress(i, name+"（已存在，跳过）")
	return true
}
