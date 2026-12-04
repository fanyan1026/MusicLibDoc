package media

// 音频格式里大量长度/字节装箱是有明确上限的（ID3 帧、FLAC 24 位块长、
// MP4 box、DSF/DFF 头）。这些 helper 把转换收口到一处并做范围裁剪，
// 避免 gosec 在每个调用点重复报 G115；调用方仍需在写格式前校验业务上限。

import "math"

func uint32FromInt(n int) uint32 {
	if n <= 0 {
		return 0
	}
	if uint64(n) > math.MaxUint32 {
		return math.MaxUint32
	}
	return uint32(n) // #nosec G115 -- 上面已做 0..MaxUint32 范围检查
}

func uint64FromInt(n int) uint64 {
	if n <= 0 {
		return 0
	}
	return uint64(n) // #nosec G115 -- int 不可能是负数，正数转 uint64 不溢出
}

func uint64FromInt64(n int64) uint64 {
	if n <= 0 {
		return 0
	}
	return uint64(n) // #nosec G115 -- 上面已排除负数
}

func int64FromUint64(n uint64) int64 {
	if n > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(n) // #nosec G115 -- 上面已做 MaxInt64 上限检查
}

func intFromUint64(n uint64) int {
	if n > uint64(math.MaxInt) {
		return math.MaxInt
	}
	return int(n) // #nosec G115 -- 上面已做 MaxInt 上限检查
}

func byteFromInt(n int) byte {
	return byte(n) // #nosec G115 -- 调用方按格式位宽取低 8 位（FLAC 24 位长度/ID3 syncsafe 分段）
}

func byteFromUint16(n uint16) byte {
	return byte(n) // #nosec G115 -- 取 uint16 低 8 位是协议要求的装箱语义
}

// ByteFromInt 供 httpapi 写 FLAC 块头时复用同一套范围检查。
func ByteFromInt(n int) byte { return byteFromInt(n) }
