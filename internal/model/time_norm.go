package model

// NormalizeUnixNano 把历史上按秒写入的时间戳（< 1e12）统一换算成纳秒，
// 与当前纳秒时间戳比较时保持同一精度。<=0 原样返回，供“未设置”判断使用。
func NormalizeUnixNano(ts int64) int64 {
	if ts <= 0 {
		return ts
	}
	const nanoThreshold int64 = 1_000_000_000_000 // 2001 年前的纳秒/2300 年后的秒都远低于/高于该阈值
	if ts < nanoThreshold {
		return ts * 1_000_000_000
	}
	return ts
}
