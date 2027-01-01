package intake

import "github.com/fanyan1026/MusicLibDoc/internal/storage"

// HashFile 计算文件完整 SHA-256（十六进制）。用于落位时的内容指纹与旧账本
// 兼容校验；标签/封面改写后的高频刷新改用 s1: 采样指纹。
func HashFile(path string) (string, error) {
	return storage.SHA256File(path)
}

// sampleFingerprintForTest 是采样指纹的测试接缝；生产直接使用
// storage.SampledFingerprint。
var sampleFingerprintForTest = storage.SampledFingerprint

// FingerprintMatches 按期望指纹格式选择校验方式：s1: 采样指纹，旧版完整
// SHA-256 十六进制仍走全量校验兼容。
func FingerprintMatches(path, expected string) (bool, error) {
	return storage.FingerprintMatches(path, expected)
}
