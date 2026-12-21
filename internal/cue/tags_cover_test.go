package cue

// TagAndRename 是「一轨一个文件」这条路径的总入口：此前只测到 isAudioNameExt，
// 分组拒绝、缺文件、歧义候选、取消、写标签失败这些分支都没跑过。
// 写标签本身走 media/tagio，这里不去伪造真实音频，只把「失败也要逐轨回报」
// 这个对外契约钉住。

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTagAndRenameRejectsEmpty(t *testing.T) {
	if _, err := TagAndRename(nil, t.TempDir(), TagOptions{}); err == nil {
		t.Fatal("nil 表应报错")
	}
	if _, err := TagAndRename(&Sheet{}, t.TempDir(), TagOptions{}); err == nil ||
		!strings.Contains(err.Error(), "没有 TRACK") {
		t.Fatalf("空轨道应报错：%v", err)
	}
}

// 一个 FILE 挂多轨（整轨写法）不能硬补标签：每轨都要出「请先分割」的错误行。
func TestTagAndRenameRejectsMultiTrackGroup(t *testing.T) {
	base := t.TempDir()
	writeAudio(t, base, "整轨.flac")
	sh := &Sheet{File: "整轨.flac", Tracks: []Track{
		{No: 1, Title: "A", Start: 0, indexed: true},
		{No: 2, Title: "B", Start: 60, indexed: true},
		{No: 3, Title: "C", Start: 120, indexed: true},
	}}
	res, err := TagAndRename(sh, base, TagOptions{})
	if err != nil {
		t.Fatalf("多轨组不应整批报错，而是逐轨回报：%v", err)
	}
	if len(res) != 3 {
		t.Fatalf("应逐轨回报 3 条：%v", res)
	}
	for _, r := range res {
		if !strings.Contains(r.Err, "请先分割") {
			t.Fatalf("每条都要说明先分割：%#v", r)
		}
		if r.Old != r.New {
			t.Fatalf("不改名：%#v", r)
		}
	}
}

// 单轨 cue 找不到文件：整批失败（没有别的轨可以继续）。
func TestTagAndRenameMissingFileSingle(t *testing.T) {
	_, err := TagAndRename(&Sheet{File: "无.flac", Tracks: []Track{{No: 1, Title: "A", indexed: true}}},
		t.TempDir(), TagOptions{})
	if err == nil || !strings.Contains(err.Error(), "找不到 cue 里写的音频文件") {
		t.Fatalf("单轨缺文件应整批报错：%v", err)
	}
}

// 目录里有多个「01 - 同名」候选：绝不猜，报错让用户修 cue。
func TestTagAndRenameAmbiguousCandidates(t *testing.T) {
	base := t.TempDir()
	writeAudio(t, base, "01 - A.flac")
	writeAudio(t, base, "01 - A.mp3")
	sh := &Sheet{File: "旧名.flac", Tracks: []Track{{No: 1, Title: "A", indexed: true}}}
	_, err := TagAndRename(sh, base, TagOptions{})
	if err == nil || !strings.Contains(err.Error(), "无法确定对应文件") {
		t.Fatalf("多候选应报错：%v", err)
	}
}

// 多轨 + 某组缺文件：逐轨回报缺文件并继续，进度回调按轨推进。
func TestTagAndRenameMissingFilePerTrack(t *testing.T) {
	base := t.TempDir()
	writeAudio(t, base, "a.flac")
	sh := &Sheet{Tracks: []Track{
		{No: 1, Title: "A", indexed: true},
		{No: 2, Title: "B", indexed: true},
	}, Groups: []Group{{File: "a.flac", Start: 0, Count: 1}, {File: "b.flac", Start: 1, Count: 1}}}
	var steps []string
	res, err := TagAndRename(sh, base, TagOptions{Progress: func(i, total int, msg string) {
		steps = append(steps, fmt.Sprintf("%d/%d %s", i, total, msg))
	}})
	if err != nil {
		t.Fatalf("缺一轨不应整批失败：%v", err)
	}
	if len(res) != 2 {
		t.Fatalf("应回报两轨：%#v", res)
	}
	last := res[1]
	if last.Err == "" || !strings.Contains(last.Err, "找不到这一轨对应的音频文件") {
		t.Fatalf("缺文件轨要写清原因：%#v", last)
	}
	if len(steps) != 2 || !strings.Contains(steps[0], "1/2") || !strings.Contains(steps[1], "第 2 轨缺文件") {
		t.Fatalf("进度要按轨回调并说清缺文件：%v", steps)
	}
}

// 取消：每轨开始前检查，取消时返回 ErrCancelled，不再往下写标签。
func TestTagAndRenameCancel(t *testing.T) {
	base := t.TempDir()
	writeAudio(t, base, "a.mp3")
	sh := &Sheet{File: "a.mp3", Tracks: []Track{{No: 1, Title: "A", indexed: true}}}
	_, err := TagAndRename(sh, base, TagOptions{Cancelled: func() bool { return true }})
	if err != ErrCancelled {
		t.Fatalf("应返回 ErrCancelled：%v", err)
	}
}

// 非音频内容写标签必然失败：错误要落在单轨结果里，而不是整批 panic/静默成功。
func TestTagAndRenameReportsWriteFailure(t *testing.T) {
	base := t.TempDir()
	writeAudio(t, base, "a.flac")
	sh := &Sheet{File: "a.flac", Tracks: []Track{{No: 1, Title: "A", indexed: true}}}
	res, err := TagAndRename(sh, base, TagOptions{})
	if err != nil {
		t.Fatalf("单轨失败不应整批报错：%v", err)
	}
	if len(res) != 1 || !strings.Contains(res[0].Err, "写标签失败") {
		t.Fatalf("应回报写标签失败：%#v", res)
	}
	if res[0].New != res[0].Old {
		t.Fatalf("写标签失败时不能改名：%#v", res[0])
	}
}

// 曲目标签摊平：曲目歌手为空回退专辑歌手；专辑歌手为空再回退曲目歌手；
// 曲号与总数都要写。
func TestTrackTagUpdatesFallbacks(t *testing.T) {
	sh := &Sheet{Album: "专辑", Artist: "专辑歌手", Date: "2020", Genre: "流行"}
	u := trackTagUpdates(sh, Track{No: 3, Title: "歌", Start: 0})
	for k, want := range map[string]string{
		"title": "歌", "artist": "专辑歌手", "albumartist": "专辑歌手",
		"album": "专辑", "year": "2020", "genre": "流行", "track": "3",
	} {
		if u[k] != want {
			t.Fatalf("%s = %q，want %q", k, u[k], want)
		}
	}
	// 空点数时不写 tracktotal（0 是不合法的曲目总数）。
	if _, ok := u["tracktotal"]; ok {
		t.Fatalf("空点数不应写 tracktotal：%v", u)
	}

	// 专辑歌手为空：albumartist 退回曲目歌手。
	sh2 := &Sheet{}
	u2 := trackTagUpdates(sh2, Track{No: 1, Title: "", Artist: "曲目歌手", Start: 0})
	if _, ok := u2["title"]; ok {
		t.Fatalf("空标题不应写 title：%v", u2)
	}
	if u2["artist"] != "曲目歌手" || u2["albumartist"] != "曲目歌手" {
		t.Fatalf("albumartist 应回退曲目歌手：%v", u2)
	}
}

// findByTrackNo：歌名对上才算认领；多处匹配或对不上但存在同曲号文件都算歧义。
func TestFindByTrackNoRules(t *testing.T) {
	base := t.TempDir()
	if p, amb := findByTrackNo(base, 1, "A"); p != "" || amb {
		t.Fatalf("空目录应无结果：%q %v", p, amb)
	}

	writeAudio(t, base, "01 - A.flac")
	if p, amb := findByTrackNo(base, 1, "a"); p == "" || amb {
		t.Fatalf("歌名大小写不敏感匹配：%q %v", p, amb)
	}
	// 同曲号但歌名不同：存在前缀文件却对不上 → 歧义，不能认领。
	if p, amb := findByTrackNo(base, 1, "B"); p != "" || !amb {
		t.Fatalf("歌名不符应算歧义：%q %v", p, amb)
	}
	// cue 没写 TITLE 且只有一个同曲号文件才敢认。
	if p, amb := findByTrackNo(base, 1, ""); p == "" || amb {
		t.Fatalf("无标题单候选应认领：%q %v", p, amb)
	}
	writeAudio(t, base, "01 - A.mp3")
	if p, amb := findByTrackNo(base, 1, "A"); p != "" || !amb {
		t.Fatalf("两个同名候选应算歧义：%q %v", p, amb)
	}
	writeAudio(t, base, "01.mp3") // 不符合「NN - 」前缀，不参与
	if p, amb := findByTrackNo(base, 2, ""); p != "" || amb {
		t.Fatalf("没有该曲号文件应空结果：%q %v", p, amb)
	}
}

// renameTo：目标已存在（别人的文件）就保持原名，不覆盖。
func TestRenameToKeepsWhenTargetExists(t *testing.T) {
	base := t.TempDir()
	src := writeAudio(t, base, "old.flac")
	writeAudio(t, base, "01 - 新名.flac")
	got := renameTo(src, Track{No: 1, Title: "新名"})
	if got != src {
		t.Fatalf("目标已存在时应保持原名：%s", got)
	}
	// 目标不存在：改名成「01 - 新名.flac」形式。
	if err := os.Rename(src, filepath.Join(base, "other.flac")); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(base, "other.flac")
	if got := renameTo(other, Track{No: 2, Title: "第二首"}); filepath.Base(got) != "02 - 第二首.flac" {
		t.Fatalf("改名规则不对：%s", got)
	}
}

// 改名发布瞬间目标被别的进程创建：必须保留源文件并逐轨报错，不能覆盖。
// 这里用测试变量模拟 renameTo 判定之后才出现的同名文件。
func TestTagAndRenameRefusesRaceTarget(t *testing.T) {
	base := t.TempDir()
	audio := filepath.Join(base, "old.wav")
	if err := os.WriteFile(audio, minimalWAVForTagTest(), 0o600); err != nil {
		t.Fatal(err)
	}
	oldRename := renameAudioNoReplace
	renameAudioNoReplace = func(src, dst string) error { return os.ErrExist }
	defer func() { renameAudioNoReplace = oldRename }()
	sh := &Sheet{File: "old.wav", Tracks: []Track{{No: 1, Title: "新名", indexed: true}}}
	res, err := TagAndRename(sh, base, TagOptions{})
	if err != nil {
		t.Fatalf("单轨改名被拒不应整批失败：%v", err)
	}
	if len(res) != 1 || !strings.Contains(res[0].Err, "目标文件已存在") {
		t.Fatalf("应回报目标已存在：%#v", res)
	}
	if res[0].New != res[0].Old {
		t.Fatalf("拒绝覆盖时应保留原路径：%#v", res[0])
	}
	if _, err := os.Stat(audio); err != nil {
		t.Fatalf("源文件不应被删除：%v", err)
	}
}

func minimalWAVForTagTest() []byte {
	const dataSize = 4
	var buf strings.Builder
	putLE := func(v uint32) {
		buf.Write([]byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)})
	}
	buf.WriteString("RIFF")
	putLE(36 + dataSize)
	buf.WriteString("WAVEfmt ")
	putLE(16)
	buf.Write([]byte{1, 0, 1, 0})
	putLE(44100)
	putLE(44100 * 2)
	buf.Write([]byte{2, 0, 16, 0})
	buf.WriteString("data")
	putLE(dataSize)
	buf.Write([]byte{0, 0, 0, 0})
	return []byte(buf.String())
}
