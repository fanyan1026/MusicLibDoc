package lossless

// 频谱分析的数学部分：自实现 radix-2 FFT + Hann 窗 + Welch 平均功率谱。
// 不引第三方数值库：部署目标是 NAS 上的单文件二进制，多一个依赖就多一份
// amd64/arm64 交叉编译与供应链成本，而 1024 点功率谱自己算不到 200 行。

import "math"

// fftRadix2 原地计算复数 FFT，n 必须是 2 的幂。
func fftRadix2(re, im []float64) {
	n := len(re)
	// 位逆序重排：把 i 与位反转后的下标对调，之后按蝶形逐层合并。
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			re[i], re[j] = re[j], re[i]
			im[i], im[j] = im[j], im[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		half := size >> 1
		step := 2 * math.Pi / float64(size)
		for start := 0; start < n; start += size {
			for k := 0; k < half; k++ {
				angle := -step * float64(k)
				wr, wi := math.Cos(angle), math.Sin(angle)
				i, j := start+k, start+k+half
				tr := wr*re[j] - wi*im[j]
				ti := wr*im[j] + wi*re[j]
				re[j] = re[i] - tr
				im[j] = im[i] - ti
				re[i] += tr
				im[i] += ti
			}
		}
	}
}

// hannWindow 返回周期型 Hann 窗（分母用 n 而不是 n-1）：
// 分帧重叠一半做 Welch 平均时，周期型窗的重叠相加才严格平坦。
func hannWindow(n int) []float64 {
	w := make([]float64, n)
	for i := range w {
		w[i] = 0.5 * (1 - math.Cos(2*math.Pi*float64(i)/float64(n)))
	}
	return w
}

// spectrumDB 对单帧加窗后做 FFT，返回 bin 0..n/2 的幅度（dB，相对满量程）。
// 幅度按窗系数的和归一化，这样同一信号在不同窗长下 dB 值可比。
func spectrumDB(frame []float64, win []float64) []float64 {
	n := len(win)
	re := make([]float64, n)
	im := make([]float64, n)
	sumWin := 0.0
	for i := 0; i < n && i < len(frame); i++ {
		re[i] = frame[i] * win[i]
		sumWin += win[i]
	}
	fftRadix2(re, im)
	out := make([]float64, n/2+1)
	scale := 2 / sumWin
	for k := range out {
		// 直流与奈奎斯特 bin 在单边谱里只出现一次，不该乘 2。
		// 必须在取 dB 之前少乘：等算成 dB 再除以 2，改的是 dB 数值而不是幅度，
		// −40dB 会变成 −20dB，凭空亮 20dB。
		sc := scale
		if k == 0 || k == n/2 {
			sc = 1 / sumWin
		}
		amp := math.Hypot(re[k], im[k]) * sc
		out[k] = 20 * math.Log10(amp+1e-12)
	}
	return out
}

// welchDB 对整段信号做 Welch 平均：分帧加窗求功率谱再平均，返回 bin 0..frame/2
// 的 dB。平均能把单帧的随机起伏压下去，让「断崖」和「台阶」这种结构特征
// 在噪声里仍然可见——这是单帧 FFT 做不到的。
func welchDB(samples []float64, frame int, win []float64) []float64 {
	if frame <= 0 || len(samples) < frame {
		return nil
	}
	hop := frame / 2
	acc := make([]float64, frame/2+1)
	frames := 0
	for start := 0; start+frame <= len(samples); start += hop {
		db := spectrumDB(samples[start:start+frame], win)
		for k, v := range db {
			// dB 先还原成线性功率再加，否则会把「平均」变成「取较大者」。
			acc[k] += math.Pow(10, v/10)
		}
		frames++
	}
	if frames == 0 {
		return nil
	}
	out := make([]float64, len(acc))
	for k, v := range acc {
		out[k] = 10 * math.Log10(v/float64(frames))
	}
	return out
}

// welchMixDB 对多声道分别做 Welch，再按功率平均成一条谱。
// 不做样本级下混：两路反相时下混会互相抵消，谱面上会出现本不存在的空洞。
// 只有一路（或另一路解不出来）时直接用它自己的谱。
func welchMixDB(chs pcmChannels, frame int, win []float64) []float64 {
	if len(chs) == 0 {
		return nil
	}
	if len(chs) == 1 {
		return welchDB(chs[0], frame, win)
	}
	acc := make([]float64, frame/2+1)
	got := 0
	for _, ch := range chs {
		db := welchDB(ch, frame, win)
		if db == nil {
			continue
		}
		if len(db) != len(acc) {
			continue
		}
		for k, v := range db {
			acc[k] += math.Pow(10, v/10)
		}
		got++
	}
	if got == 0 {
		return nil
	}
	out := make([]float64, len(acc))
	for k, v := range acc {
		out[k] = 10 * math.Log10(v/float64(got))
	}
	return out
}
