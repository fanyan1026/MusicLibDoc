package store

import (
	"os"
	"path/filepath"
	"testing"
)

// 音乐根配成软链时，体检必须遍历到真实子目录：目录探测跟随软链，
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

	p := probeOneRootFull(link, []string{link}, nil)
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

// 软链根解析失败（目标不存在/中途断开）时不能退回 WalkDir(软链)，否则只遍历到
// 1 个目录就得出「可读可写、全绿」的假结论——实际情况是整个库一个子目录都没查。
func TestProbeOneRootFullBrokenSymlinkIsNotGreen(t *testing.T) {
	base := t.TempDir()
	link := filepath.Join(base, "music-link")
	if err := os.Symlink(filepath.Join(base, "not-exist"), link); err != nil {
		t.Skip("当前环境不支持创建符号链接（Windows 需开发者模式或管理员）：" + err.Error())
	}

	p := probeOneRootFull(link, []string{link}, nil)
	if p.Readable && p.Writable && len(p.Failed) == 0 {
		t.Fatalf("断链根不应给出全绿结论：%+v", p)
	}
	if len(p.Failed) == 0 {
		t.Fatal("断链根必须记录失败项")
	}
	if p.Dir != link {
		t.Fatalf("结果应保留用户配置的软链路径，实际 %s", p.Dir)
	}
	if p.SubTotal != 0 {
		t.Fatalf("未能遍历时不应伪造子目录数：%d", p.SubTotal)
	}
}

// 体检会实际创建临时文件探测写权限，库内子目录软链只能指向已配置音乐根或
// allowed_symlink_dirs；指到库外时必须跳过，不能把库外目录纳入读写体检。
func TestProbeOneRootFullSkipsChildSymlinkOutsideLibrary(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "music")
	outside := filepath.Join(base, "outside")
	for _, d := range []string{filepath.Join(root, "album"), filepath.Join(outside, "secret")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(root, "outside-link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skip("当前环境不支持创建符号链接（Windows 需开发者模式或管理员）：" + err.Error())
	}

	setAllowedSymlinkTargets(nil)
	p := probeOneRootFull(root, []string{root}, nil)
	if p.SubTotal != 1 || p.Checked != 2 {
		t.Fatalf("库外软链不应计入体检目录：SubTotal=%d Checked=%d failed=%+v", p.SubTotal, p.Checked, p.Failed)
	}
	for _, f := range p.Failed {
		if f.Dir == link {
			t.Fatalf("库外软链不应被探测或报失败：%+v", f)
		}
	}

	setAllowedSymlinkTargets([]string{outside})
	t.Cleanup(func() { setAllowedSymlinkTargets(nil) })
	p = probeOneRootFull(root, []string{root}, nil)
	if p.SubTotal < 2 || p.Checked < 3 {
		t.Fatalf("白名单内的软链仍应继续体检：SubTotal=%d Checked=%d", p.SubTotal, p.Checked)
	}
}
