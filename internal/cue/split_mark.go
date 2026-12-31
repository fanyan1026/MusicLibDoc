package cue

// 分轨完成标记（doneMark）：续切时用来判断同名输出是否真是本 cue 上次切出来的。
// 标记文件隐藏（.名.mlddone），不被音频收集器当成曲目；单独成文件避免 split.go
// 超过单文件行数门禁。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/filetx"
	"github.com/fanyan1026/MusicLibDoc/internal/storage"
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
	// 目标输出本身的指纹：同名文件被外部替换/截断/改写时必须判定失配重切；
	// 老版本标记缺这些字段，同样按一次失配保守重切。
	DstSize int64  `json:"dst_size"`
	DstMod  int64  `json:"dst_mtime"`
	DstHash string `json:"dst_hash"`
}

// markSampleBytes 是输出内容指纹的采样窗口大小。切 1000 首时对每个输出
// 全量 SHA-256 会额外读完整磁盘数据；改为头/中/尾固定窗口采样（小文件仍
// 全量读取），写入标记与续切校验都只需约 192KB/首，同时仍能发现同大小、
// mtime 被还原的首字节/中段/尾部篡改。
const markSampleBytes = storage.FingerprintSampleBytes

func fileContentHash(path string) (string, error) {
	return storage.SampledFingerprint(path)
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
	di, err := os.Stat(dst)
	if err != nil {
		return err
	}
	dstHash, err := fileContentHash(dst)
	if err != nil {
		return err
	}
	m := doneMark{Src: filepath.Base(audio), Size: fi.Size(), Mod: fi.ModTime().UnixNano(),
		Start: t.Start, Dur: dur, Tags: r.tagFingerprint(t),
		DstSize: di.Size(), DstMod: di.ModTime().UnixNano(), DstHash: dstHash}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	mp := doneMarkPath(dst)
	// 临时名由 filetx 唯一化：同一输出目录被两个切分任务同时写时，固定的
	// ".tmp" 会互相截断，最后 rename 出去的可能是半份 JSON。
	return filetx.WriteFile(mp, b, filetx.Options{SyncDir: true})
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
	if m.DstHash == "" || m.DstSize != st.Size() || m.DstMod != st.ModTime().UnixNano() {
		return false
	}
	legacyHash := !strings.HasPrefix(m.DstHash, storage.SampledFingerprintPrefix)
	var dstHash string
	var herr error
	if legacyHash {
		// 旧版标记存的是完整 SHA-256：升级后首次续切按全量校验兼容，命中后
		// 顺手升级为 s1: 采样指纹，后续续切不再整文件读。
		dstHash, herr = storage.SHA256File(dst)
	} else {
		dstHash, herr = fileContentHash(dst)
	}
	if herr != nil || dstHash != m.DstHash {
		return false
	}
	if legacyHash {
		if upgraded, uerr := fileContentHash(dst); uerr == nil {
			m.DstHash = upgraded
			if b, merr := json.Marshal(m); merr == nil {
				// 升级写失败不影响本次跳过：下次续切仍走旧格式兼容校验。
				_ = filetx.WriteFile(doneMarkPath(dst), b, filetx.Options{SyncDir: true})
			}
		}
	}
	r.out = append(r.out, dst)
	r.noteProgress(i, name+"（已存在，跳过）")
	return true
}
