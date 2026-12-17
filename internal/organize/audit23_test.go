package organize

// 审计 23 的回归：未知无损容器不能被评为低于 MP3；日韩分开建目录时按语种对齐；
// 反推模板不得出现两个 {分类}。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/media"
)

func TestQualityScoreUnknownLossless(t *testing.T) {
	mp3 := QualityScore(&media.AudioInfo{Format: ".mp3", Codec: "mp3", Bits: 16, Rate: 44100})
	for _, in := range []*media.AudioInfo{
		{Format: ".wv", Codec: "wv", Bits: 16, Rate: 44100},
		{Format: ".tta", Codec: "tta", Bits: 16, Rate: 44100},
		{Format: ".tak", Codec: "tak", Bits: 16, Rate: 44100},
	} {
		if score := QualityScore(in); score <= mp3 {
			t.Fatalf("%s 得分 %d 不高于 MP3 %d，覆盖方向会反过来", in.Format, score, mp3)
		}
	}
	unknown := QualityScore(&media.AudioInfo{Format: ".xyz", Codec: "xyz", Bits: 24, Rate: 96000})
	if unknown != 0 {
		t.Fatalf("未知格式得分=%d，期望 0（按不确定处理）", unknown)
	}
	if BetterThan(mp3, unknown) || BetterThan(unknown, mp3) {
		t.Fatal("分数缺失时不应判定谁更好")
	}
}

func TestAlignRegionMapSplitsJapanKorea(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"日本", "韩国"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	m := map[string]string{"JP": "日韩", "KR": "日韩", "KP": "日韩", "CN": "华语"}
	out, _ := AlignRegionMap(root, m, "欧美")
	if out["JP"] != "日本" {
		t.Fatalf("JP→%q，期望 日本", out["JP"])
	}
	if out["KR"] != "韩国" {
		t.Fatalf("KR→%q，期望 韩国", out["KR"])
	}
	if out["KP"] != "韩国" {
		t.Fatalf("KP→%q，期望 韩国", out["KP"])
	}
	if out["CN"] != "华语" {
		t.Fatalf("CN→%q，期望 华语", out["CN"])
	}
}

func TestShapeToTemplateNoDuplicateCategory(t *testing.T) {
	// 华语/男歌手/周杰伦/专辑：4 层目录，角色只有 专辑艺人 + 分类。
	sh := pathShape{layers: 5, yearPos: "none", nameStyle: "plain"}
	tpl, notes := shapeToTemplate(sh, true)
	if n := strings.Count(tpl, "{分类}"); n != 1 {
		t.Fatalf("模板 %q 里 {分类} 出现 %d 次，期望 1", tpl, n)
	}
	if !strings.Contains(notes, "省略") {
		t.Fatalf("notes 未提示省略多余层：%q", notes)
	}
}
