package lossless

// 位深注水检测：24bit 文件里如果低 8 位恒为 0，说明它其实是 16bit 内容
// 左移上来的。这一条不依赖频谱，只看整数样本的尾零分布，误判率极低，
// 因此单独成文件、单独测。
//
// 已知边界：16→24 位转换时如果加了 TPDF 抖动（LosslessChecker 的「抖动填充
// 检测」专门抓这个），低位就不全是零了，本函数会放过。那是另一种伪装，
// 需要噪声底落在 -88~-104dBFS 且频谱平坦才能识别，代价高，暂不做。

// CheckBitDepth 统计低位恒零的程度，返回 (有效位深, 是否疑似注水)。
// samples 是原生位深的整数样本（按 bits 右对齐，可能带正负号）。
func CheckBitDepth(samples []int32, bits int) (int, bool) {
	if bits < 16 || len(samples) < 2048 {
		return bits, false
	}
	tz := make([]int, len(samples))
	for i, s := range samples {
		tz[i] = trailingZeros(s, bits)
	}
	sortInts(tz)
	// 取 2% 分位而不是最小值：个别样本刚好等于 0 或整数值会把最小值拉满，
	// 而「整批样本的低位都是零」才是注水的证据。
	p2 := tz[len(tz)/50]
	effective := bits - p2
	if bits-effective >= 2 {
		return effective, true
	}
	return bits, false
}

// trailingZeros 数一个样本在 bits 位宽内末尾有多少个 0。
func trailingZeros(v int32, bits int) int {
	if v == 0 {
		return bits
	}
	n := 0
	for n < bits && v&1 == 0 {
		v >>= 1
		n++
	}
	return n
}

// sortInts 是插入排序：样本数最多几百 k，但只在测试与单文件路径上跑，
// 引 sort 包也行，这里保持零额外依赖的写法便于后续内联优化。
func sortInts(v []int) {
	for i := 1; i < len(v); i++ {
		for j := i; j > 0 && v[j] < v[j-1]; j-- {
			v[j], v[j-1] = v[j-1], v[j]
		}
	}
}
