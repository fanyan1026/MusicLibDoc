package httpapi

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
	"github.com/fanyan1026/MusicLibDoc/internal/playback"
)

func TestPlayCacheLimitsDefault(t *testing.T) {
	t.Setenv(envkeys.PlayCacheMaxMB, "")
	t.Setenv(envkeys.PlayCacheWatermarkMB, "")
	maxBytes, watermarkBytes := playback.Limits()
	if maxBytes != 500*1024*1024 || watermarkBytes != 350*1024*1024 {
		t.Fatalf("默认试听缓存上限不对：max=%d watermark=%d", maxBytes, watermarkBytes)
	}
}

func TestPlayCacheLimitsOverrideAndClamp(t *testing.T) {
	t.Setenv(envkeys.PlayCacheMaxMB, "200")
	t.Setenv(envkeys.PlayCacheWatermarkMB, "150")
	maxBytes, watermarkBytes := playback.Limits()
	if maxBytes != 200*1024*1024 || watermarkBytes != 150*1024*1024 {
		t.Fatalf("环境变量覆盖失败：max=%d watermark=%d", maxBytes, watermarkBytes)
	}

	t.Setenv(envkeys.PlayCacheWatermarkMB, "250")
	_, watermarkBytes = playback.Limits()
	if watermarkBytes != 140*1024*1024 {
		t.Fatalf("水位高于上限时应回退到 70%%：watermark=%d", watermarkBytes)
	}

	t.Setenv(envkeys.PlayCacheMaxMB, "1")
	t.Setenv(envkeys.PlayCacheWatermarkMB, "")
	maxBytes, watermarkBytes = playback.Limits()
	if maxBytes != 50*1024*1024 || watermarkBytes != 35*1024*1024 {
		t.Fatalf("低于下限时应夹到 50MB/35MB：max=%d watermark=%d", maxBytes, watermarkBytes)
	}
}

func TestPlayCacheLimitsInvalidValueFallsBack(t *testing.T) {
	t.Setenv(envkeys.PlayCacheMaxMB, "not-a-number")
	t.Setenv(envkeys.PlayCacheWatermarkMB, "")
	maxBytes, watermarkBytes := playback.Limits()
	if maxBytes != 500*1024*1024 || watermarkBytes != 350*1024*1024 {
		t.Fatalf("非法值应回退默认：max=%d watermark=%d", maxBytes, watermarkBytes)
	}
}
