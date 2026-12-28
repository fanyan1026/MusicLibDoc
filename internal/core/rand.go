package core

import (
	"crypto/rand"
	"encoding/hex"
)

// FillRandom 用系统密码学随机源填满 buf。
// Go 1.24+ 起 crypto/rand.Read 永不返回错误：底层随机源不可用时进程直接中止，
// 因此这里不存在降级到时间戳/PID 的弱随机分支，调用方也不需要各自处理错误。
func FillRandom(buf []byte) {
	_, _ = rand.Read(buf)
}

// RandHex 返回 n 字节密码学随机数的十六进制表示（小写，长度 2n）。
func RandHex(n int) string {
	if n <= 0 {
		return ""
	}
	b := make([]byte, n)
	FillRandom(b)
	return hex.EncodeToString(b)
}
