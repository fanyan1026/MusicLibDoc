package albummeta

import (
	"context"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/provider"
)

// 第二十五份复审：专辑详情抓取必须从任务上下文派生。任务取消后应立刻
// 收手，而不是把 9 个网易云入口或 QQ 两段接口的总预算走完。
func TestAlbumDetailStopsOnCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cfg, cleanup := provider.WithCtx(Obj{}, ctx)
	defer cleanup()

	start := time.Now()
	if d := provider.NeteaseAlbumDetail(cfg, "audit25"); d != nil {
		t.Fatalf("已取消的上下文不应返回详情：%+v", d)
	}
	if d := provider.QqAlbumDetail(cfg, "audit25mid"); d != nil {
		t.Fatalf("QQ 详情在已取消上下文下不应返回数据：%+v", d)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("取消后仍耗时 %v，说明没有共用任务上下文", elapsed)
	}
}
