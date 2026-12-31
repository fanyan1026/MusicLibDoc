package storage

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"os"
	"strings"
)

// 内容指纹统一格式：
//   - 入库落位：完整 SHA-256（64 位小写十六进制），一次流式计算；
//   - 标签/内嵌歌词改写后的目标指纹与 CUE 完成标记：带版本前缀的采样指纹，
//     小文件全量读取，大文件只读头/中/尾固定窗口，避免 NAS 上每次写标签都
//     把整首歌再读一遍。
const (
	// FingerprintSampleBytes 是单个采样窗口大小；大文件最多读取 3 个窗口。
	FingerprintSampleBytes int64 = 64 << 10
	// SampledFingerprintPrefix 区分采样指纹与旧版完整 SHA-256。
	SampledFingerprintPrefix = "s1:"
)

// SHA256File 返回文件的完整 SHA-256（小写十六进制），用于落位指纹和旧版
// 完成标记/账本记录的兼容校验。
func SHA256File(path string) (string, error) {
	f, err := os.Open(path) // #nosec G304 -- 调用方传入库内/目标文件路径
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// SampledFingerprint 返回带 s1: 前缀的采样内容指纹。指纹包含文件大小与头/中/尾
// 固定窗口，可发现采样区域内的同大小、mtime 还原篡改；窗口之间的空洞属于已知
// 边界，需要绝对完整性时应使用 SHA256File。
func SampledFingerprint(path string) (string, error) {
	f, err := os.Open(path) // #nosec G304 -- 调用方传入库内/目标文件路径
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	size := st.Size()
	if size < 0 {
		return "", os.ErrInvalid
	}
	h := sha256.New()
	var meta [8]byte
	binary.BigEndian.PutUint64(meta[:], uint64(size)) // #nosec G115 -- 上面已拒绝负值
	_, _ = h.Write(meta[:])
	readSample := func(off, n int64) error {
		if n <= 0 {
			return nil
		}
		buf := make([]byte, n)
		got, rerr := io.ReadFull(io.NewSectionReader(f, off, n), buf)
		if rerr != nil && rerr != io.EOF && rerr != io.ErrUnexpectedEOF {
			return rerr
		}
		_, _ = h.Write(buf[:got])
		return nil
	}
	if size <= 3*FingerprintSampleBytes {
		if err := readSample(0, size); err != nil {
			return "", err
		}
	} else {
		for _, off := range []int64{0, (size - FingerprintSampleBytes) / 2, size - FingerprintSampleBytes} {
			if err := readSample(off, FingerprintSampleBytes); err != nil {
				return "", err
			}
		}
	}
	return SampledFingerprintPrefix + hex.EncodeToString(h.Sum(nil)), nil
}

// FingerprintMatches 按期望指纹的格式选择校验方式：s1: 走采样指纹，旧版
// 64 位十六进制走完整 SHA-256；空期望指纹视为无指纹（返回 false）。
func FingerprintMatches(path, expected string) (bool, error) {
	if expected == "" {
		return false, nil
	}
	if strings.HasPrefix(expected, SampledFingerprintPrefix) {
		got, err := SampledFingerprint(path)
		if err != nil {
			return false, err
		}
		return got == expected, nil
	}
	got, err := SHA256File(path)
	if err != nil {
		return false, err
	}
	return got == expected, nil
}
