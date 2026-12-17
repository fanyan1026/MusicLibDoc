package organize

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/media"
)

// 库形状反推：5 种真实见过的库，检查猜出来的模板能复现它。
func TestDetectTemplateShapes(t *testing.T) {
	root := "/vol2/1000/music"
	cases := []struct {
		name  string
		paths []string
		want  string
	}{
		{
			name: "分类/艺人/年份在前/曲号-歌名",
			paths: []string{
				root + "/华语/周杰伦/2005 - 十一月的萧邦/01 - 夜曲.flac",
				root + "/华语/周杰伦/2003 - 叶惠美/02 - 以父之名.flac",
				root + "/欧美/Adele/2015 - 25/01 - Hello.flac",
			},
			want: "{分类}/{专辑艺人}/{年} - {专辑}/{曲号:02} - {歌名}",
		},
		{
			name: "专辑 (年份)",
			paths: []string{
				root + "/华语/周杰伦/十一月的萧邦 (2005)/01 - 夜曲.flac",
				root + "/华语/周杰伦/叶惠美 (2003)/02 - 以父之名.flac",
			},
			want: "{分类}/{专辑艺人}/{专辑} ({年})/{曲号:02} - {歌名}",
		},
		{
			name: "不带年份",
			paths: []string{
				root + "/华语/周杰伦/十一月的萧邦/01 - 夜曲.flac",
				root + "/华语/周杰伦/叶惠美/02 - 以父之名.flac",
			},
			want: "{分类}/{专辑艺人}/{专辑}/{曲号:02} - {歌名}",
		},
		{
			name: "艺人/年份独立/专辑",
			paths: []string{
				root + "/周杰伦/2005/十一月的萧邦/01 - 夜曲.flac",
				root + "/周杰伦/2003/叶惠美/02 - 以父之名.flac",
			},
			want: "{专辑艺人}/{年}/{专辑}/{曲号:02} - {歌名}",
		},
		{
			name: "扁平 艺人/专辑/曲号.歌名",
			paths: []string{
				root + "/周杰伦/十一月的萧邦/01. 夜曲.flac",
				root + "/周杰伦/叶惠美/02. 以父之名.flac",
			},
			want: "{专辑艺人}/{专辑}/{曲号:02}. {歌名}",
		},
	}
	for _, c := range cases {
		g, ok := DetectTemplate(c.paths, root)
		if !ok {
			t.Fatalf("%s：没反推出来", c.name)
		}
		if g.Template != c.want {
			t.Errorf("%s：模板不对\n得到 %s\n期望 %s\n备注 %s", c.name, g.Template, c.want, g.Note)
		}
		if g.Matched != len(c.paths) || g.Ratio != 1 {
			t.Errorf("%s：覆盖率算错 %d/%d", c.name, g.Matched, g.Total)
		}
	}
}

func TestDetectTemplatePicksMajority(t *testing.T) {
	root := "/music"
	paths := []string{
		root + "/华语/周杰伦/2005 - 十一月的萧邦/01 - 夜曲.flac",
		root + "/华语/周杰伦/2005 - 十一月的萧邦/02 - 发如雪.flac",
		root + "/华语/周杰伦/2005 - 十一月的萧邦/03 - 黑色毛衣.flac",
		root + "/华语/周杰伦/十一月的萧邦/09 - 逆鳞.flac", // 少数派：没年份
	}
	g, ok := DetectTemplate(paths, root)
	if !ok {
		t.Fatal("没反推出来")
	}
	if g.Template != "{分类}/{专辑艺人}/{年} - {专辑}/{曲号:02} - {歌名}" {
		t.Fatalf("应取多数派，得到 %s", g.Template)
	}
	if g.Matched != 3 || g.Total != 4 {
		t.Fatalf("覆盖率应 3/4，得到 %d/%d", g.Matched, g.Total)
	}
	if g.Ratio < 0.7 || g.Ratio > 0.76 {
		t.Fatalf("比例算错：%v", g.Ratio)
	}
}

// 模板里写 "{专辑} ({年})"，缺年份时不能留下 "专辑 ()"。
func TestRenderDropsEmptyBrackets(t *testing.T) {
	vars := map[string]string{"专辑": "十一月的萧邦", "年": "", "曲号": "", "歌名": "夜曲", "分类": "", "专辑艺人": "周杰伦"}
	layers := RenderPath("{分类}/{专辑艺人}/{专辑} ({年})/{曲号:02} - {歌名}", vars)
	joined := strings.Join(layers, "/")
	if strings.Contains(joined, "()") || strings.Contains(joined, "（）") {
		t.Fatalf("空括号没清掉：%s", joined)
	}
	if layers[1] != "十一月的萧邦" {
		t.Fatalf("专辑层不对：%q", layers[1])
	}
	if layers[2] != "夜曲" {
		t.Fatalf("文件名层不对：%q", layers[2])
	}
}

// 复用已有专辑目录：库里是「2005 - 十一月的萧邦」，待整理里一首缺年份的
// 同专辑歌曲，应落进已有目录，而不是新建「十一月的萧邦」。
func TestReuseExistingAlbumDir(t *testing.T) {
	base := t.TempDir()
	music := filepath.Join(base, "music")
	inbox := filepath.Join(base, "inbox")
	existing := filepath.Join(music, "周杰伦", "2005 - 十一月的萧邦")
	if err := os.MkdirAll(existing, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := makeWAV(filepath.Join(existing, "07 - 园游会.wav"), 1); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		t.Fatal(err)
	}
	// 缺年份、缺曲号的同专辑歌曲
	src := filepath.Join(inbox, "黑色毛衣.wav")
	if err := makeWAV(src, 2); err != nil {
		t.Fatal(err)
	}

	// makeWAV 不带标签，用一份等价的 AudioInfo 走 PlanFile，路径与真实读标签一致。
	info := &media.AudioInfo{
		Path: src, Title: "黑色毛衣", Artist: "周杰伦", AlbumArtist: "周杰伦",
		Album: "十一月的萧邦", Track: "", Size: 1024,
	}

	rule := Rule{Template: DefaultTemplate, Root: music, Inbox: inbox}
	it := PlanFile(info, rule, nil)
	if it.DstDir != filepath.Join(music, "周杰伦", "十一月的萧邦") {
		t.Fatalf("基准路径不对：%s", it.DstDir)
	}
	dirs := func(dir string) []string {
		names := []string{}
		ents, err := os.ReadDir(dir)
		if err != nil {
			return names
		}
		for _, e := range ents {
			if e.IsDir() {
				names = append(names, e.Name())
			}
		}
		return names
	}
	alt, ok := pickReusedAlbumDir(it.DstDir, dirs)
	if !ok {
		t.Fatal("应该能认出已有的同专辑目录")
	}
	if alt != "2005 - 十一月的萧邦" {
		t.Fatalf("复用目录名不对：%s", alt)
	}
}
