package media

import (
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
)

func TestCoverThumbTTLDefault(t *testing.T) {
	t.Setenv(envkeys.CoverThumbTTLDays, "")
	if got := coverThumbTTL(); got != 30*24*time.Hour {
		t.Fatalf("默认封面缩略图 TTL 应为 30 天，实际 %v", got)
	}
}

func TestCoverThumbTTLOverrideAndClamp(t *testing.T) {
	t.Setenv(envkeys.CoverThumbTTLDays, "45")
	if got := coverThumbTTL(); got != 45*24*time.Hour {
		t.Fatalf("45 天覆盖失败：%v", got)
	}

	t.Setenv(envkeys.CoverThumbTTLDays, "1")
	if got := coverThumbTTL(); got != 7*24*time.Hour {
		t.Fatalf("低于下限应夹到 7 天：%v", got)
	}

	t.Setenv(envkeys.CoverThumbTTLDays, "99999")
	if got := coverThumbTTL(); got != 3650*24*time.Hour {
		t.Fatalf("高于上限应夹到 3650 天：%v", got)
	}

	t.Setenv(envkeys.CoverThumbTTLDays, "bad")
	if got := coverThumbTTL(); got != 30*24*time.Hour {
		t.Fatalf("非法值应回退默认：%v", got)
	}
}
