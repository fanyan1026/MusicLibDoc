package media

// 标签读写：FLAC 的 Vorbis Comment、MP3 的 ID3v2。用于读取音频里的内嵌歌词、
// 标题/艺人/专辑，以及把歌词写回内嵌（写入时按“只留一份 LYRICS”的规则清理）。

import (
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"github.com/fanyan1026/MusicLibDoc/internal/tagio"
)

func MakeID3Frame(ver byte, id string, body []byte) []byte {
	out := append([]byte(nil), []byte(id)...)
	var size [4]byte
	if ver == 4 {
		n := len(body)
		size[0], size[1], size[2], size[3] = byteFromInt(n>>21)&0x7F, byteFromInt(n>>14)&0x7F, byteFromInt(n>>7)&0x7F, byteFromInt(n)&0x7F
	} else {
		binary.BigEndian.PutUint32(size[:], uint32FromInt(len(body)))
	}
	out = append(out, size[:]...)
	out = append(out, 0, 0)
	out = append(out, body...)
	return out
}

func APICFrameVersion(ver byte, cover []byte) []byte {
	normalized, mime, err := NormalizeCoverForEmbedding(cover)
	if err == nil {
		cover = normalized
	} else {
		// RewriteMP3 会在写文件前返回此错误；这里的回退只保证直接构造帧时
		// 不把未知或尚未转换的格式伪装成 JPEG。
		mime = EmbeddedCoverMIME(cover)
		if mime == "" {
			mime = "application/octet-stream"
		}
	}
	body := []byte{0} // ISO-8859-1
	body = append(body, []byte(mime)...)
	body = append(body, 0, 3) // 封面图
	body = append(body, []byte("Cover")...)
	body = append(body, 0)
	body = append(body, cover...)
	return MakeID3Frame(ver, "APIC", body)
}

// writeAtomicStream 用于大文件重写：音频正文直接 io.Copy 到临时文件，
// 不再把整个音频读进内存再复制一份。MP3/FLAC 这类“头小、正文大”的格式
// 峰值从 2~3 倍文件大小降到只占标签/元数据大小。
func writeAtomicStream(path string, fn func(io.Writer) error) error {
	mode := os.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode()
	}
	return writeAtomicStreamMode(path, mode, fn)
}

// syncDirLogged 目录 fsync，失败记 WARN。
// 和 store.syncDirQuiet 是一对「同名不同待遇」的旧账：那边写 config 时不吵日志，
// 这边写音频后要能在日志里看到 fsync 失败的线索，所以两份都得留、名字必须区分。
func syncDirLogged(path string) {
	d, err := os.Open(path) // #nosec G304 -- path 是调用方刚写入文件的父目录，仅用于目录 fsync
	if err != nil {
		store.Logf("WARN", "Failed to open directory for fsync: "+path+"："+err.Error())
		return
	}
	if err := d.Sync(); err != nil {
		store.Logf("WARN", "Directory fsync failed: "+path+"："+err.Error())
	}
	_ = d.Close()
}

func writeAtomicStreamMode(path string, mode os.FileMode, fn func(io.Writer) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".ldtmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if err := fn(f); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	// exFAT/NTFS/SMB/CIFS 不支持 chmod，权限设置失败不能阻断写标签。
	_ = f.Chmod(mode)
	// rename 前刷文件内容；目录同步放在 rename 后 best-effort，减少掉电后
	// “目录项已更新、内容没落盘”的空文件窗口。
	// SMB/NFS/exFAT 常在 sync 阶段才报 ENOSPC/EIO，这里必须把错误当成写失败，
	// 否则未落盘的半截内容会被 rename 成正式文件。
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	store.PreserveOwner(tmp, path)
	if err := atomicfs.RenameRetry(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	syncDirLogged(filepath.Dir(path))
	return nil
}

// ReadAudio 统一入口，按扩展名分发。
func ReadAudio(path string) (info *AudioInfo, err error) {
	ext := strings.ToLower(filepath.Ext(path))
	defer func() {
		if err == nil || tagio.KindOf(err) != "" {
			return
		}
		err = &tagio.Error{
			Kind:    tagio.KindReadFailed,
			Op:      "read",
			Format:  ext,
			Message: err.Error(),
			Cause:   err,
		}
	}()
	if !tagio.CapsFor(ext).Read {
		return nil, &tagio.Error{
			Kind:    tagio.KindUnsupportedFormat,
			Op:      "read",
			Format:  ext,
			Message: "暂不支持该音频格式",
		}
	}
	// 0 字节文件不是可解析音频。部分容器解析器对空文件很宽容，会返回空元数据
	// 而不是报错；这里统一拒绝，避免扫描把空壳当成正常曲目。
	if info, statErr := os.Stat(path); statErr != nil {
		return nil, statErr
	} else if info.Size() == 0 {
		return nil, &tagio.Error{
			Kind:    tagio.KindReadFailed,
			Op:      "read",
			Format:  ext,
			Message: "音频文件为空",
		}
	}
	switch ext {
	case ".flac":
		return ReadFLAC(path)
	case ".mp3":
		return ReadMP3(path)
	case ".m4a", ".m4b", ".mp4":
		return ReadM4A(path)
	case ".wav":
		return ReadWAV(path)
	case ".ape":
		return ReadAPE(path)
	case ".dsf":
		return ReadDSF(path)
	case ".dff":
		return ReadDFF(path)
	case ".ogg", ".opus", ".oga":
		return ReadOgg(path)
	case ".wma", ".asf":
		return ReadWMA(path)
	}
	return nil, &tagio.Error{
		Kind:    tagio.KindUnsupportedFormat,
		Op:      "read",
		Format:  ext,
		Message: "暂不支持该音频格式",
	}
}
