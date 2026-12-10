package store

import (
	"os"
	"path/filepath"
	"testing"
)

// 音乐根配成软链时，体检必须遍历到真实子目录：CheckDirAccess 跟随软链，
// 但 WalkDir 不跟随，只查根会得到「1 个目录、全绿」的假结论。
func TestProbeOneRootFullFollowsRootSymlink(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "pool", "music")
	sub := filepath.Join(real, "album")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "music-link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("当前环境不支持创建符号链接（Windows 需开发者模式或管理员）：" + err.Error())
	}

	p := probeOneRootFull(link, nil)
	if !p.Readable {
		t.Fatalf("软链根应可读，失败项：%+v", p.Failed)
	}
	if p.SubTotal < 1 || p.Checked < 2 {
		t.Fatalf("软链根必须遍历真实子目录，SubTotal=%d Checked=%d", p.SubTotal, p.Checked)
	}
	if p.Dir != link {
		t.Fatalf("结果应保留用户配置的软链路径，实际 %s", p.Dir)
	}
	for _, f := range p.Failed {
		if len(f.Dir) >= len(link) && f.Dir[:len(link)] == link {
			continue
		}
		if filepath.IsAbs(f.Dir) && len(f.Dir) >= len(real) && f.Dir[:len(real)] == real {
			t.Fatalf("失败项应展示配置路径而非真实路径：%s", f.Dir)
		}
	}
}
