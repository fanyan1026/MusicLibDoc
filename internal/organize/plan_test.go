package organize

// 规划器的单元测试。全部是纯函数，不需要真实文件系统，
// 所以可以穷举「缺标签 / 撞名 / 多碟 / 非法字符」这些真实库里最常见的坑。

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/media"
)

func ai(path, title, artist, album, track string, comments ...media.Comment) *media.AudioInfo {
	return &media.AudioInfo{
		Path:     path,
		Format:   strings.TrimPrefix(filepath.Ext(path), "."),
		Title:    title,
		Artist:   artist,
		Album:    album,
		Track:    track,
		Comments: comments,
	}
}

func flac16() *media.AudioInfo {
	return &media.AudioInfo{Codec: "flac", Bits: 16, Rate: 44100}
}

func testRule(root string) Rule {
	return Rule{
		Root:  root,
		Inbox: filepath.Join(root, "待整理"),
		Categories: []CategoryRule{
			{Dir: "中文歌手", CJK: true},
			{Dir: "欧美歌手", Keywords: []string{"pop", "rock"}},
		},
	}
}

func TestPlanFullTags(t *testing.T) {
	root := "/music"
	info := ai("/music/待整理/亚特兰提斯.flac", "亚特兰提斯", "飞儿乐团", "亚特兰提斯", "1",
		media.Comment{Key: "DATE", Value: "2011"})
	it := PlanFile(info, testRule(root), nil)

	want := filepath.Join(root, "中文歌手", "飞儿乐团", "2011 - 亚特兰提斯", "01 - 亚特兰提斯.flac")
	if it.Dst != want {
		t.Fatalf("目标路径不对\n want %s\n  got %s", want, it.Dst)
	}
	if it.Conflict != "" {
		t.Fatalf("不该有冲突：%s (%s)", it.Conflict, it.Reason)
	}
	if it.Category != "中文歌手" {
		t.Fatalf("分类判定错了：%q", it.Category)
	}
}

func TestPlanNormalizesFullDateToYear(t *testing.T) {
	// FLAC 的 DATE 常写成 2011-05-06，ID3 TDRC 甚至带时间。{年} 直接取原值会
	// 生成「2011-05-06 - 专辑」，而 stripAlbumYear / AlbumDirKey 只认四位年份，
	// 同专辑复用与去重会一起失效。
	root := "/music"
	info := ai("/music/待整理/亚特兰提斯.flac", "亚特兰提斯", "飞儿乐团", "亚特兰提斯", "1",
		media.Comment{Key: "DATE", Value: "2011-05-06"})
	it := PlanFile(info, testRule(root), nil)
	dir := filepath.Join(root, "中文歌手", "飞儿乐团", "2011 - 亚特兰提斯")
	if it.DstDir != dir {
		t.Fatalf("完整日期应归一成四位年份\n want %s\n  got %s", dir, it.DstDir)
	}
	// 与另一位歌手/另一首同专辑曲目算出的目录键必须相同，才能复用同一目录。
	if AlbumDirKey(dir) != AlbumDirKey(filepath.Join(root, "中文歌手", "飞儿乐团", "2011 - 亚特兰提斯")) {
		t.Fatal("同专辑目录键不一致")
	}
}

func TestNormalizeYear(t *testing.T) {
	cases := map[string]string{
		"2011":                "2011",
		"2011-05-06":          "2011",
		"2011-05-06T12:00:00": "2011",
		"(1999)":              "1999",
		"":                    "",
		"未知":                  "",
	}
	for in, want := range cases {
		if got := normalizeYear(in); got != want {
			t.Fatalf("normalizeYear(%q)=%q，应为 %q", in, got, want)
		}
	}
}

func TestPlanMissingYearKeepsAlbumOnly(t *testing.T) {
	// 年份缺失时，"2011 - 专辑" 这一层不能变成 "- 专辑"。
	root := "/music"
	info := ai("/music/待整理/夜曲.flac", "夜曲", "周杰伦", "十一月的萧邦", "3")
	it := PlanFile(info, testRule(root), nil)

	dir := filepath.Join(root, "中文歌手", "周杰伦", "十一月的萧邦")
	if it.DstDir != dir {
		t.Fatalf("目录不对\n want %s\n  got %s", dir, it.DstDir)
	}
	if it.DstName != "03 - 夜曲.flac" {
		t.Fatalf("文件名不对：%q", it.DstName)
	}
}

func TestPlanConflictExists(t *testing.T) {
	root := "/music"
	info := ai("/music/待整理/夜曲.flac", "夜曲", "周杰伦", "十一月的萧邦", "3")
	probe := func(p string) (bool, int) { return true, QualityScore(flac16()) }
	it := PlanFile(info, testRule(root), probe)
	if it.Conflict != "exists" {
		t.Fatalf("应当识别成已存在，实际 %q", it.Conflict)
	}
}

func TestPlanDuplicateWithinBatch(t *testing.T) {
	// 同一批里两个文件算出同一个目标：第二个必须被判成 dup，
	// 否则执行阶段会变成"先写进去再发现撞名"。
	root := "/music"
	seen := map[string]bool{}
	probe := func(p string) (bool, int) { return seen[p], 0 }
	r := testRule(root)

	first := ai("/music/待整理/a.flac", "夜曲", "周杰伦", "十一月的萧邦", "3")
	i1 := PlanFile(first, r, probe)
	seen[i1.Dst] = true

	second := ai("/music/待整理/b.flac", "夜曲", "周杰伦", "十一月的萧邦", "3")
	i2 := PlanFile(second, r, probe)

	if i1.Conflict != "" {
		t.Fatalf("第一个不该冲突：%q", i1.Conflict)
	}
	if i2.Conflict != "dup" && i2.Conflict != "exists" {
		t.Fatalf("第二个应判成重复，实际 %q", i2.Conflict)
	}
}

func TestPlanUnsafeChars(t *testing.T) {
	root := "/music"
	info := ai("/music/待整理/x.flac", `A/B:C*?"<>|`, "歌手", "专辑", "1")
	it := PlanFile(info, testRule(root), nil)
	if strings.ContainsAny(it.DstName, `/\:*?"<>|`) {
		t.Fatalf("文件名仍含非法字符：%q", it.DstName)
	}
	// 标题里的斜杠不能变成子目录：模板分层在渲染之前完成，字段值里的 "/" 必须被清洗。
	if strings.Contains(it.DstDir, "A/B") || strings.Contains(it.DstName, "A/B") {
		t.Fatalf("字段里的斜杠被当成路径分隔符了：%s / %s", it.DstDir, it.DstName)
	}
}

func TestPlanNoTags(t *testing.T) {
	root := "/music"
	// 全部标签为空，只剩文件名和父目录可用。
	info := ai("/music/待整理/2011 - 亚特兰提斯/02 - 亚特兰提斯.flac", "", "", "", "")
	it := PlanFile(info, testRule(root), nil)

	if it.Album != "亚特兰提斯" {
		t.Fatalf("应从目录名反推专辑，实际 %q", it.Album)
	}
	if it.Title != "亚特兰提斯" {
		t.Fatalf("应从文件名反推标题，实际 %q", it.Title)
	}
	if it.Artist != fallbackArtist {
		t.Fatalf("艺人应回落到兜底值，实际 %q", it.Artist)
	}
	if it.Conflict != "unknown" {
		t.Fatalf("缺标签应标为不确定，实际 %q", it.Conflict)
	}
	if len(it.Notes) == 0 {
		t.Fatalf("缺标签要给出说明")
	}
	if !strings.Contains(it.DstDir, fallbackArtist) {
		t.Fatalf("目标目录应包含兜底艺人：%s", it.DstDir)
	}
}

func TestPlanMultiDisc(t *testing.T) {
	root := "/music"
	d1 := ai("/music/待整理/x.flac", "夜曲", "周杰伦", "十一月的萧邦", "3",
		media.Comment{Key: "DISCNUMBER", Value: "1"})
	d2 := ai("/music/待整理/y.flac", "发如雪", "周杰伦", "十一月的萧邦", "3",
		media.Comment{Key: "DISCNUMBER", Value: "2"})

	i1 := PlanFile(d1, testRule(root), nil)
	i2 := PlanFile(d2, testRule(root), nil)

	if strings.Contains(i1.DstDir, "Disc") {
		t.Fatalf("单碟不该出现 Disc 目录：%s", i1.DstDir)
	}
	if !strings.Contains(i2.DstDir, "Disc 2") {
		t.Fatalf("多碟第 2 碟应在 Disc 2 目录下：%s", i2.DstDir)
	}
	// 同一曲号在不同碟里不能撞名——这是碟盘层存在的意义。
	if i1.Dst == i2.Dst {
		t.Fatalf("两碟的同一曲号算到了同一个目标：%s", i1.Dst)
	}
}

func TestPlanInboxRootNotUsedAsAlbum(t *testing.T) {
	// 文件直接躺在待整理目录里且没有专辑标签时，不能拿「待整理」当专辑名，
	// 否则每首歌都会被塞进 艺人/inbox/ 下面。
	root := "/music"
	inbox := filepath.Join(root, "待整理")
	r := testRule(root)
	info := ai(filepath.Join(inbox, "发如雪.flac"), "发如雪", "周杰伦", "", "1")
	it := PlanFile(info, r, nil)
	if strings.Contains(it.DstDir, "待整理") {
		t.Fatalf("待整理目录名被当成专辑了：%s", it.DstDir)
	}
	if it.Album != fallbackAlbum {
		t.Fatalf("专辑应回落到兜底值，实际 %q", it.Album)
	}
}

func TestPlanNoCategoryRule(t *testing.T) {
	// 规则表为空时，{分类} 层必须整体消失，不能在根目录下留一个空名目录。
	root := "/music"
	info := ai("/music/待整理/夜曲.flac", "夜曲", "周杰伦", "十一月的萧邦", "3")
	r := Rule{Root: root, Inbox: filepath.Join(root, "待整理")}
	it := PlanFile(info, r, nil)
	dir := filepath.Join(root, "周杰伦", "十一月的萧邦")
	if it.DstDir != dir {
		t.Fatalf("目录不对\n want %s\n  got %s", dir, it.DstDir)
	}
}

func TestRenderPathDropsEmptyLayers(t *testing.T) {
	layers := RenderPath("{分类}/{艺人}/x", map[string]string{"分类": "", "艺人": "A"})
	if len(layers) != 2 || layers[0] != "A" {
		t.Fatalf("空层没丢掉：%#v", layers)
	}
}

func TestQualityRanking(t *testing.T) {
	flac24 := &media.AudioInfo{Codec: "flac", Bits: 24, Rate: 96000}
	flac16 := &media.AudioInfo{Codec: "flac", Bits: 16, Rate: 44100}
	mp3 := &media.AudioInfo{Codec: "mp3", Rate: 44100}
	dsd := &media.AudioInfo{Codec: "dsd_lsbf", Bits: 1, Rate: 352800}

	if !BetterThan(QualityScore(flac24), QualityScore(flac16)) {
		t.Fatalf("24bit/96k 应优于 16bit/44.1k")
	}
	if !BetterThan(QualityScore(flac16), QualityScore(mp3)) {
		t.Fatalf("FLAC 应优于 MP3")
	}
	if BetterThan(QualityScore(mp3), QualityScore(mp3)) {
		t.Fatalf("同分不应被判为更优")
	}
	if QualityScore(&media.AudioInfo{}) != 0 {
		t.Fatalf("完全无信息时应返回 0（无法判断）")
	}
	if !BetterThan(QualityScore(dsd), QualityScore(flac16)) {
		t.Fatalf("DSD 应优于 16bit FLAC")
	}
}

func TestSummarize(t *testing.T) {
	items := []Item{
		{Dst: "a"},
		{Dst: "b", Conflict: "exists"},
		{Dst: "c", Conflict: "unknown"},
	}
	s := Summarize(items)
	if s.Total != 3 || s.Ready != 1 || s.Conflicts != 1 || s.Uncertain != 1 {
		t.Fatalf("统计不对：%+v", s)
	}
}

func TestRenderPathSplitsSlashInsideValue(t *testing.T) {
	vars := map[string]string{"分类": "华语/女歌手", "艺人": "蔡依林", "专辑": "2003 - 看我72变", "歌名": "说爱你"}
	got := RenderPath("{分类}/{艺人}/{专辑}/{歌名}", vars)
	want := []string{"华语", "女歌手", "蔡依林", "2003 - 看我72变", "说爱你"}
	if len(got) != len(want) {
		t.Fatalf("层数 %d，想要 %d：%v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("第 %d 层 = %q，想要 %q（全部：%v）", i, got[i], want[i], got)
		}
	}
}

func TestPlanKeepsSlashInsideValuesInOneLayer(t *testing.T) {
	// 歌名/艺人里的 "/" 不能被当成目录分隔：否则最后一层变目录、文件名被截断，
	// 艺人 "AC/DC" 还会多一级目录。变量在进入模板前就该换掉分隔符。
	root := "/music"
	info := ai("/music/待整理/夜曲.flac", "夜曲/借口", "AC/DC", "Black Ice", "1")
	r := Rule{Root: root, Inbox: filepath.Join(root, "待整理")}
	it := PlanFile(info, r, nil)
	wantDir := filepath.Join(root, "AC／DC", "Black Ice")
	if it.DstDir != wantDir {
		t.Fatalf("目录不对\n want %s\n  got %s", wantDir, it.DstDir)
	}
	name := filepath.Base(it.Dst)
	if !strings.HasPrefix(name, "01 - ") || !strings.Contains(name, "夜曲／借口") {
		t.Fatalf("文件名被截断：%q", name)
	}
	if strings.Contains(name, string(filepath.Separator)) {
		t.Fatalf("文件名里还有分隔符：%q", name)
	}
}
