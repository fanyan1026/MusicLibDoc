package spectra

// 谱面持久层：压缩精度、按签名清理、中间段选取、频率轴还原。

import (
	"math"
	"path/filepath"
	"testing"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	s := Open(filepath.Join(t.TempDir(), "spectra.sqlite"))
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func rowOf(seg, segs int, db []float64) Row {
	nyq := 22050.0
	return Row{
		Rate: 44100, NyquistHz: nyq, CutoffHz: 19811, Level: "fake",
		Reasons: []string{"hf_cliff"}, Segment: seg, Segments: segs,
		StartS: float64(seg) * 84.5, DB: db,
	}
}

func TestBinsRoundTripWithinHalfDB(t *testing.T) {
	db := []float64{-0.1, -12.3, -44.4, -63.7, -95.2, -120}
	got := decodeBins(encodeBins(db))
	if len(got) != len(db) {
		t.Fatalf("点数 %d != %d", len(got), len(db))
	}
	for i := range db {
		if db[i] < -63 {
			if got[i] != -63 {
				t.Fatalf("第 %d 点 %v 应被夹到 -63，实际 %v", i, db[i], got[i])
			}
			continue
		}
		if math.Abs(got[i]-db[i]) > 0.5+1e-9 {
			t.Fatalf("第 %d 点 %v 还原成 %v，误差超过 0.5dB", i, db[i], got[i])
		}
	}
	// 深于 -63dB 的按 -63 存，避免 int8 溢出；画布下沿 -120dB 只是网格。
	if got[4] != -63 || got[5] != -63 {
		t.Fatalf("-95.2/-120 应按 -63 存：%v", got)
	}
}

func TestPutGetAndPruneOldSignature(t *testing.T) {
	s := newStore(t)
	row := rowOf(1, 3, []float64{-20, -40, -60})
	if err := s.Put("t1", "sig-a", row); err != nil {
		t.Fatalf("写盘失败：%v", err)
	}
	got, ok := s.Get("t1", "sig-a", 1)
	if !ok {
		t.Fatal("刚写的段应能读到")
	}
	if got.Level != "fake" || got.CutoffHz != 19811 || got.Segment != 1 || got.Segments != 3 {
		t.Fatalf("元数据读回不对：%+v", got)
	}
	if len(got.Freqs) != len(got.DB) || len(got.DB) != 3 {
		t.Fatalf("频率轴没还原：%+v", got)
	}
	if err := s.Put("t1", "sig-a", rowOf(2, 3, []float64{-10, -30, -50})); err != nil {
		t.Fatalf("写第二段失败：%v", err)
	}
	if n := len(s.GetAll("t1", "sig-a")); n != 2 {
		t.Fatalf("同签名应有两段，实际 %d", n)
	}
	// 文件被替换（签名变化）：旧签名的行必须被清掉，否则库会一直变大。
	if err := s.Put("t1", "sig-b", rowOf(0, 3, []float64{-5, -15, -25})); err != nil {
		t.Fatalf("写新签名失败：%v", err)
	}
	if n := len(s.GetAll("t1", "sig-a")); n != 0 {
		t.Fatalf("旧签名行应被删除，还剩 %d 条", n)
	}
	if n := s.Count(); n != 1 {
		t.Fatalf("库里应只剩 1 行，实际 %d", n)
	}
}

func TestGetAllPicksMiddleSegment(t *testing.T) {
	s := newStore(t)
	s.Put("t2", "sig", rowOf(0, 3, []float64{-1, -2}))
	s.Put("t2", "sig", rowOf(1, 3, []float64{-3, -4}))
	s.Put("t2", "sig", rowOf(2, 3, []float64{-5, -6}))
	rows := s.GetAll("t2", "sig")
	if len(rows) != 3 {
		t.Fatalf("应有 3 段，实际 %d", len(rows))
	}
	for i, r := range rows {
		if r.Segment != i {
			t.Fatalf("排序后第 %d 条是段 %d", i, r.Segment)
		}
	}
}

func TestFreqsMatchDownsampleFormula(t *testing.T) {
	nyq, n := 22050.0, 512
	fr := freqs(nyq, n)
	if fr[0] != 0 {
		t.Fatalf("首个频点是 %v", fr[0])
	}
	// 与 lossless.downsampleSpectrum 的 round(lo*10)/10 口径一致
	last := float64(n-1) * nyq / float64(n)
	if math.Abs(fr[n-1]-math.Round(last*10)/10) > 1e-9 {
		t.Fatalf("末个频点 %v 与公式 %v 不一致", fr[n-1], math.Round(last*10)/10)
	}
}

func TestOpenBadDirDegradesGracefully(t *testing.T) {
	// 路径指到不可能创建的位置：读写都返回空值，不 panic、不报错给上层。
	s := Open(filepath.Join("Z:", "nope", "spectra.sqlite"))
	if _, ok := s.Get("t1", "sig", 0); ok {
		t.Fatal("坏路径不该命中")
	}
	if s.Count() != 0 {
		t.Fatal("坏路径下计数应为 0")
	}
}
