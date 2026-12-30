package artistmeta

import (
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/state"
)

func TestParseMainAndFeat(t *testing.T) {
	info := Parse("周杰伦 feat. 费玉清")
	if info.Main != "周杰伦" || info.Kind != "normal" || len(info.Feat) != 1 || info.Feat[0] != "费玉清" {
		t.Fatalf("Parse 结果异常: %+v", info)
	}
	for _, raw := range []string{"A feat.B", "A ft. B", "A，合唱B"} {
		if f := FeatOf(raw); len(f) == 0 || strings.HasPrefix(f[0], ".") {
			t.Fatalf("%q 的合作艺人异常: %v", raw, f)
		}
	}
	if got := Parse("周杰伦"); len(got.Feat) != 0 {
		t.Fatalf("无 feat 时合作艺人应为空: %+v", got)
	}
	if got := Parse("群星"); got.Main != "群星" || got.Kind != "various" {
		t.Fatalf("群星解析异常: %+v", got)
	}
	if got := Parse(""); got.Main != "其他" || got.Kind != "other" {
		t.Fatalf("空歌手应归为其他: %+v", got)
	}
}

func TestNormKeyAndCanonicalName(t *testing.T) {
	a, b := NormKey("周杰伦"), NormKey(" 周杰伦 ")
	if a == "" || a != b {
		t.Fatalf("归一化键不稳定: %q vs %q", a, b)
	}
	aliases := map[string]string{NormKey("Jay Chou"): "周杰伦"}
	if got := CanonicalName("jay chou", aliases); got != "周杰伦" {
		t.Fatalf("别名归一结果 = %q", got)
	}
}

func TestAlbumArtistOfPrefersTagAndThreshold(t *testing.T) {
	tracks := []model.Track{
		{Display: state.Display{AlbumArtistTag: "周杰伦", ArtistMain: "周杰伦"}},
		{Display: state.Display{AlbumArtistTag: "周杰伦", ArtistMain: "周杰伦"}},
		{Display: state.Display{AlbumArtistTag: "", ArtistMain: "周杰伦"}},
	}
	info := AlbumArtistOf(tracks, nil)
	if info.Main != "周杰伦" || info.Share < 0.6 {
		t.Fatalf("标签投票结果异常: %+v", info)
	}
	// 单条弱证据标签不能劫持整张专辑。
	weak := []model.Track{
		{Display: state.Display{AlbumArtistTag: "群星", ArtistMain: "群星"}},
		{Display: state.Display{ArtistMain: "周杰伦"}},
		{Display: state.Display{ArtistMain: "周杰伦"}},
	}
	if got := AlbumArtistOf(weak, nil); got.Main == "群星" {
		t.Fatalf("弱标签不应决定专辑艺人: %+v", got)
	}
}

func TestAlbumGroupInfoOfStableAndSingle(t *testing.T) {
	one := []model.Track{{Display: state.Display{ArtistMain: "周杰伦", AlbumName: "七里香"}}}
	info := AlbumGroupInfoOf(one)
	if info.AlbumID == "" || info.ArtistID == "" || !info.Single || info.AlbumArtist != "周杰伦" {
		t.Fatalf("单曲分组信息异常: %+v", info)
	}
	two := append(one, model.Track{Display: state.Display{ArtistMain: "周杰伦", AlbumName: "七里香"}})
	if again := AlbumGroupInfoOf(one); again != info {
		t.Fatalf("相同输入分组结果应稳定: %+v vs %+v", info, again)
	}
	if AlbumGroupInfoOf(two).Single {
		t.Fatal("两首曲目不应标记为单曲")
	}
}

func TestNormalizeFallbackAlbumNames(t *testing.T) {
	tracks := []model.Track{
		{Path: `C:\Music\周杰伦\七里香`, Display: state.Display{AlbumName: "", AlbumDisplay: ""}},
		{Path: `/music/x/y`, Display: state.Display{AlbumName: "已有专辑", AlbumDisplay: "已有专辑"}},
		{Path: `/music/x/y`, Display: state.Display{AlbumName: "", AlbumDisplay: ""}},
	}
	NormalizeFallbackAlbumNames(tracks)
	if got := tracks[0].AlbumName; got != "" {
		t.Fatalf("同目录只有兜底名时不应改写: %q", got)
	}
	if got := tracks[2].AlbumName; got != "已有专辑" {
		t.Fatalf("兜底名应归并到已有专辑名: %q", got)
	}
	if got := tracks[2].AlbumDisplay; got != "已有专辑" {
		t.Fatalf("兜底显示名应归并: %q", got)
	}
}
