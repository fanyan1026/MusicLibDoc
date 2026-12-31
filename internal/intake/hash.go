package intake

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
)

// HashFile 计算文件内容 SHA-256（十六进制）。用于入库账本记录落位内容指纹，
// 撤销前比对，防止同大小文件被替换且 mtime 被改回后绕过大小/时间校验。
func HashFile(path string) (string, error) {
	f, err := os.Open(path) // #nosec G304 -- path 为账本记录/调用方校验后的库内音频文件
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
