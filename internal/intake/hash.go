package intake

import "github.com/fanyan1026/MusicLibDoc/internal/storage"

// HashFile 计算文件完整 SHA-256（十六进制）。用于落位时的内容指纹与旧账本
// 兼容校验；标签/封面改写后的高频刷新改用 SampleFileFingerprint 采样指纹。
func HashFile(path string) (string, error) {
	return storage.SHA256File(path)
}

// SampleFileFingerprint 返回带版本前缀 s1: 的采样内容指纹（小文件全量，
// 大文件头/中/尾固定窗口），与 CUE 完成标记保持同一口径。
func SampleFileFingerprint(path string) (string, error) {
	return storage.SampledFingerprint(path)
}

// FingerprintMatches 按期望指纹格式选择校验方式：s1: 采样指纹，旧版完整
// SHA-256 十六进制仍走全量校验兼容。
func FingerprintMatches(path, expected string) (bool, error) {
	return storage.FingerprintMatches(path, expected)
}
