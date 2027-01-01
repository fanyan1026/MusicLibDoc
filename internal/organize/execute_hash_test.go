package organize

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/storage"
)

// 落位复制在开启 ComputeHash 时顺带流式计算完整 SHA-256（无租约快路径与带租约
// 逐块路径都要正确），账本直接复用 Outcome.Hash，不再对源/目标文件额外全量读盘；
// 未开启的路径（撤销、改路径等）不计算哈希，但仍正常落位。
func TestExecuteItemStreamsFullContentHash(t *testing.T) {
	cases := []struct {
		name        string
		withAlive   bool
		computeHash bool
	}{
		{name: "fast_copy_hash", computeHash: true},
		{name: "alive_checked_hash", withAlive: true, computeHash: true},
		{name: "fast_copy_no_hash"},
		{name: "alive_checked_no_hash", withAlive: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			src := filepath.Join(root, "inbox", "01 - 测试.wav")
			if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := makeWAV(src, 2); err != nil {
				t.Fatal(err)
			}
			want, err := storage.SHA256File(src)
			if err != nil {
				t.Fatal(err)
			}
			dstDir := filepath.Join(root, "lib", "歌手", "专辑")
			it := Item{Src: src, Dst: filepath.Join(dstDir, "01 - 测试.wav"), DstDir: dstDir, DstName: "01 - 测试.wav"}
			opt := ExecOptions{ComputeHash: tc.computeHash}
			if tc.withAlive {
				opt.Alive = func() bool { return true }
			}
			out := ExecuteItem(it, opt)
			if out.Status != ExecPlaced {
				t.Fatalf("应落位成功：%s %#v", out.Status, out.Notes)
			}
			if !tc.computeHash {
				if out.Hash != "" {
					t.Fatalf("未开启 ComputeHash 时不应计算内容哈希：%q", out.Hash)
				}
				return
			}
			if out.Hash == "" || out.Hash != want {
				t.Fatalf("Outcome.Hash 应等于复制内容的完整 SHA-256：got=%q want=%q", out.Hash, want)
			}
			if ok, ferr := storage.FingerprintMatches(it.Dst, out.Hash); ferr != nil || !ok {
				t.Fatalf("账本指纹应按完整 SHA-256 校验通过：ok=%v err=%v", ok, ferr)
			}
		})
	}
}
