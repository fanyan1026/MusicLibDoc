package lossless

// 位深注水检测：24bit 文件里如果低 8 位恒为 0，说明它其实是 16bit 内容
// 左移上来的。这一条不依赖频谱，只看整数样本的尾零分布，误判率极低，
// 因此单独成文件、单独测。
//
// 已知边界：16→24 位转换时如果加了 TPDF 抖动（LosslessChecker 的「抖动填充
// 检测」专门抓这个），低位就不全是零了，本函数会放过。那是另一种伪装，
// 需要噪声底落在 -88~-104dBFS 且频谱平坦才能识别，代价高，暂不做。

const (
	// bitDepthMinSamples 是能做统计的样本数下限。
	bitDepthMinSamples = 2048
	// bitDepthZeroMax 是「这段能不能拿来判」的零样本占比上限：超过一半是
	// 数字静音时，尾零分布没有意义（0 的尾零恒等于位宽），直接不判。
	bitDepthZeroMax = 0.5
	// bitDepthQuantile 取 2% 分位：个别样本恰好是整数会拉高最小值，
	// 而「整批样本低位都是零」才是注水的证据。
	bitDepthQuantile = 0.02
)

// CheckBitDepth 统计低位恒零的程度，返回 (有效位深, 是否疑似注水)。
// samples 是原生位深的整数样本（按 bits 右对齐，可能带正负号），bits 上限 32。
// 零样本不参与统计：一段间奏静音会被误读成「低 8 位全零」。
func CheckBitDepth(samples []int32, bits int) (int, bool) {
	eff, padded, _ := checkBitDepth(samples, bits)
	return eff, padded
}

// checkBitDepth 额外返回 decided：这段是否有足够非零样本下结论。
// 静音/过短片段会返回 decided=false，让调用方继续看后面的采样段。
func checkBitDepth(samples []int32, bits int) (int, bool, bool) {
	if bits < 16 || bits > 32 || len(samples) < bitDepthMinSamples {
		return bits, false, false
	}
	hist, nz := zeroHistogram(samples, bits)
	if float64(nz) < bitDepthZeroMax*float64(len(samples)) {
		return bits, false, false
	}
	p2 := lowQuantile(hist, nz)
	effective := bits - p2
	if bits-effective >= 2 {
		return effective, true, true
	}
	return bits, false, true
}

// zeroHistogram 统计非零样本的尾零个数分布。桶只有 bits+1 个，
// 用计数排序语义替代排序：样本数可达几十万，排序是纯浪费。
func zeroHistogram(samples []int32, bits int) ([]int, int) {
	hist := make([]int, bits+1)
	nz := 0
	for _, s := range samples {
		if s == 0 {
			continue
		}
		nz++
		hist[trailingZeros(s, bits)]++
	}
	return hist, nz
}

// lowQuantile 在直方图上取 nz 个样本的 2% 分位（升序第 nz*2% 个）。
// 没有样本时返回 0（= 没有样本低位恒零，有效位深等于标称），
// 不能返回 bits：那会让 effective=0 并被误判成注水。
func lowQuantile(hist []int, nz int) int {
	if nz <= 0 {
		return 0
	}
	idx := int(float64(nz) * bitDepthQuantile)
	cum := 0
	for v, c := range hist {
		cum += c
		if cum > idx {
			return v
		}
	}
	return len(hist) - 1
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
