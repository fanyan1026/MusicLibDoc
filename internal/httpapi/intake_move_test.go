package httpapi

// 最近入库工作台的改路径逻辑：随行文件里只有同名歌词跟音频走，
// 专辑封面是整张专辑共用的，必须留在原专辑目录。

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
)

func TestRepathedSidecarsFollowsSongLyricOnly(t *testing.T) {
	oldDst := filepath.Join("lib", "周杰伦", "2005 - 十一月的萧邦", "09 - 发如雪.flac")
	old := []string{
		filepath.Join("lib", "周杰伦", "2005 - 十一月的萧邦", "09 - 发如雪.lrc"),
		filepath.Join("lib", "周杰伦", "2005 - 十一月的萧邦", "cover.jpg"),
	}
	placed := []string{filepath.Join("lib", "华语", "周杰伦", "2005 - 十一月的萧邦", "09 - 发如雪.lrc")}
	got := app.New().Intake.RepathedSidecars(old, oldDst, placed)
	if len(got) != 2 {
		t.Fatalf("应保留封面 + 新歌词共 2 个，实际 %v", got)
	}
	// 顺序：先保住不跟着走的封面，再拼这次落位的新文件。
	if !strings.HasSuffix(got[0], "cover.jpg") {
		t.Fatalf("封面应保持原路径，实际 %q", got[0])
	}
	if got[1] != placed[0] {
		t.Fatalf("歌词应换成新路径，实际 %q", got[1])
	}
	// 旧歌词路径不能残留：否则撤销会把不存在的文件再搬一次。
	for _, sc := range got {
		if sc == old[0] {
			t.Fatalf("旧歌词路径不应留在随行清单里：%v", got)
		}
	}
}

func TestRepathedSidecarsIgnoresOtherLyrics(t *testing.T) {
	// 同专辑另一首歌的歌词不该被当成「这首的歌词」换掉。
	oldDst := filepath.Join("lib", "a", "a.flac")
	other := filepath.Join("lib", "a", "b.lrc")
	if got := app.New().Intake.RepathedSidecars([]string{other}, oldDst, nil); len(got) != 1 || got[0] != other {
		t.Fatalf("别的歌词应原样保留，实际 %v", got)
	}
}
