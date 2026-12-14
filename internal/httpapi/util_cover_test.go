package httpapi

// 纯函数与 IO 重排这一层的用例：这些函数以前 0%，但它们决定
// 「设置是否真变了」「同名时间戳怎么合并」「访客拿到的是不是脱敏骨架」
// 「M4A 能不能边下边播」「封面块有没有被写进播放缓存」。全部不依赖平台网络。

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/sysids"
)

func TestSameStringList(t *testing.T) {
	base := []interface{}{"a", "b", "c"}
	cases := []struct {
		name   string
		a, b   interface{}
		expect bool
	}{
		{"顺序无关", base, []string{"c", "a", "b", "b"}, false},
		{"完全相同", base, []interface{}{"a", "b", "c"}, true},
		{"有空格", []interface{}{" a ", "b"}, []string{"a", " b"}, true},
		{"少一项", base, []interface{}{"a", "b"}, false},
		{"多一项", []interface{}{"a"}, []interface{}{"a", "b"}, false},
		{"两边都空", nil, []interface{}{}, true},
		{"空串被忽略", []interface{}{"", "a"}, []interface{}{"a"}, true},
		{"顺序不同但内容同", []interface{}{"x", "y"}, []interface{}{"y", "x"}, true},
	}
	for _, c := range cases {
		if got := SameStringList(c.a, c.b); got != c.expect {
			t.Fatalf("%s：got %v want %v", c.name, got, c.expect)
		}
	}
}

func TestMergeSameTimeForPlay(t *testing.T) {
	entries := []core.Entry{
		{Start: 1.0, Text: "English"},
		{Start: 1.0, Text: "中文"},
		{Start: 2.0, Text: "单独一行"},
		{Start: 3.0, Text: "A"},
		{Start: 3.0, Text: "B"},
		{Start: 3.0, Text: "C"},
	}
	out := MergeSameTimeForPlay(entries)
	if len(out) != 4 {
		t.Fatalf("同时间戳两两合并后应有 4 条：%v", out)
	}
	first := out[0].(core.Obj)
	if core.Str(first["text"]) != "English\n中文" {
		t.Fatalf("同时间戳应拼成多行、英文在上：%q", first["text"])
	}
	if core.NumOr(first["t"], 0) != 1.0 {
		t.Fatalf("时间戳错误：%v", first["t"])
	}
	// 三条同时间戳：只合并前两条，第三条单独成行（与老版一致）
	last := out[3].(core.Obj)
	if core.Str(last["text"]) != "C" {
		t.Fatalf("第三条应单独一行：%q", last["text"])
	}
	if got := MergeSameTimeForPlay(nil); len(got) != 0 {
		t.Fatalf("空输入应返回空：%v", got)
	}
}

func TestViewerSkeletonStripsAndReuses(t *testing.T) {
	if got := app.ViewerSkeleton(nil); got != nil {
		t.Fatalf("nil 曲库应返回 nil：%v", got)
	}

	album := core.Obj{"id": "al1", "name": "专辑", "dir": "/music/a", "path": "/music/a", "tracks": []interface{}{core.Obj{"id": "t1"}}}
	lib := core.Obj{
		"albums":  []core.Obj{album},
		"artists": []core.Obj{{"id": "ar1", "name": "某人", "albums": []core.Obj{album}}},
		"orphans": []core.Obj{{"id": "o1", "path": "/music/x.flac", "name": "孤儿"}},
	}
	out := app.ViewerSkeleton(lib)

	albums, _ := out["albums"].([]core.Obj)
	if len(albums) != 1 {
		t.Fatalf("专辑数 = %d", len(albums))
	}
	if _, ok := albums[0]["tracks"]; ok {
		t.Fatal("骨架必须剥掉 tracks")
	}
	if _, ok := albums[0]["dir"]; ok {
		t.Fatal("骨架必须剥掉 dir")
	}
	if _, ok := albums[0]["path"]; ok {
		t.Fatal("骨架必须剥掉 path")
	}
	if core.Str(albums[0]["name"]) != "专辑" {
		t.Fatalf("其余字段应保留：%v", albums[0])
	}
	// 原始对象不能被就地改掉
	if _, ok := album["tracks"]; !ok {
		t.Fatal("viewerSkeleton 不应改写传入的曲库")
	}

	artists, _ := out["artists"].([]core.Obj)
	if len(artists) != 1 {
		t.Fatalf("歌手数 = %d", len(artists))
	}
	inner, _ := artists[0]["albums"].([]core.Obj)
	if len(inner) != 1 {
		t.Fatalf("歌手下的专辑数 = %d", len(inner))
	}
	if _, ok := inner[0]["path"]; ok {
		t.Fatal("歌手下的专辑也必须脱敏")
	}

	orphans, _ := out["orphans"].([]core.Obj)
	if len(orphans) != 1 {
		t.Fatalf("孤儿数 = %d", len(orphans))
	}
	if _, ok := orphans[0]["path"]; ok {
		t.Fatal("孤儿记录也要剥掉 path")
	}
}

func TestViewerSkeletonInterfaceSlices(t *testing.T) {
	lib := core.Obj{
		"albums": []interface{}{
			core.Obj{"id": "al1", "name": "A", "path": "/p"},
			"原样保留的其它元素",
		},
		"artists": []interface{}{
			core.Obj{"id": "ar1", "albums": []interface{}{core.Obj{"id": "al1", "name": "A", "path": "/p"}}},
			42,
		},
	}
	out := app.ViewerSkeleton(lib)
	albums, _ := out["albums"].([]interface{})
	if len(albums) != 2 {
		t.Fatalf("专辑数 = %d", len(albums))
	}
	if _, ok := albums[0].(core.Obj)["path"]; ok {
		t.Fatal("interface 分支也要剥掉 path")
	}
	if albums[1] != "原样保留的其它元素" {
		t.Fatalf("非 Obj 元素应原样保留：%v", albums[1])
	}
	artists, _ := out["artists"].([]interface{})
	if len(artists) != 2 || artists[1] != 42 {
		t.Fatalf("歌手 slice 处理错误：%v", artists)
	}
}

func TestACLEvictLocked(t *testing.T) {
	old := aclGate.m
	t.Cleanup(func() { aclGate.m = old })

	// nil map：直接返回
	aclGate.m = nil
	aclEvictLocked(time.Now())
	if aclGate.m != nil {
		t.Fatal("nil map 不应被创建")
	}

	now := time.Now()
	// 只有过期项：清掉后不触发「按时间淘汰最旧」
	m := map[string]aclEntry{
		"old1": {allow: true, expires: now.Add(-time.Minute)},
		"old2": {allow: false, expires: now.Add(-time.Second)},
		"live": {allow: true, expires: now.Add(time.Minute)},
	}
	aclGate.m = m
	aclEvictLocked(now)
	if len(aclGate.m) != 1 {
		t.Fatalf("过期项应全部清掉，剩 %d 条", len(aclGate.m))
	}
	if _, ok := aclGate.m["live"]; !ok {
		t.Fatal("未过期项不应被删")
	}

	// 超过 3/4 上限：再按过期时间淘汰最旧的那部分
	m = map[string]aclEntry{}
	for i := 0; i < aclCacheLimit+100; i++ {
		m[string(rune('a'+i%26))+time.Duration(i).String()] = aclEntry{allow: true, expires: now.Add(time.Duration(i) * time.Second)}
	}
	aclGate.m = m
	before := len(aclGate.m)
	aclEvictLocked(now)
	if len(aclGate.m) > before {
		t.Fatalf("淘汰后不能变多：%d -> %d", before, len(aclGate.m))
	}
	if len(aclGate.m) > aclCacheLimit*3/4 {
		t.Fatalf("应裁到 3/4 上限以内，实际 %d", len(aclGate.m))
	}
}

func TestM4AFaststart(t *testing.T) {
	box := func(typ string, payload []byte) []byte {
		b := make([]byte, 0, 8+len(payload))
		n := 8 + len(payload)
		b = append(b, byte(n>>24), byte(n>>16), byte(n>>8), byte(n))
		b = append(b, []byte(typ)...)
		b = append(b, payload...)
		return b
	}
	ftyp := box("ftyp", []byte("isom0000"))
	mdat := box("mdat", []byte("AUDIO"))
	moov := box("moov", []byte("MVHD"))

	// moov 在 mdat 之后：需要前移
	data := append(append(append([]byte{}, ftyp...), mdat...), moov...)
	out := M4AFaststart(data)
	if out == nil {
		t.Fatal("moov 在尾部的文件应当重排")
	}
	if len(out) != len(data) {
		t.Fatalf("重排不应改变长度：%d vs %d", len(out), len(data))
	}
	types := []string{}
	for _, b := range media.M4AParseBoxes(out, 0, len(out)) {
		types = append(types, b.Typ)
	}
	if len(types) != 3 || types[0] != "ftyp" || types[1] != "moov" || types[2] != "mdat" {
		t.Fatalf("重排后顺序应为 ftyp/moov/mdat：%v", types)
	}

	// 本来就 faststart：返回 nil 保持原文件
	if out := M4AFaststart(append(append(append([]byte{}, ftyp...), moov...), mdat...)); out != nil {
		t.Fatal("moov 已在前时不应重排")
	}
	// 缺 moov 或缺 mdat：返回 nil
	if out := M4AFaststart(mdat); out != nil {
		t.Fatal("缺 moov 应返回 nil")
	}
	if out := M4AFaststart(nil); out != nil {
		t.Fatal("空数据应返回 nil")
	}
}

func TestFlacStripPictures(t *testing.T) {
	block := func(last bool, typ byte, body []byte) []byte {
		h := byte(typ & 0x7F)
		if last {
			h |= 0x80
		}
		n := len(body)
		return append([]byte{h, byte(n >> 16), byte(n >> 8), byte(n)}, body...)
	}

	streaminfo := block(false, 0, bytes.Repeat([]byte{0}, 34))
	// PICTURE 必须是「最后一块」（置 0x80），否则解析器会继续把音频帧当块头读，
	// 而且剥离后需要把 0x80 补到最后一个保留块（STREAMINFO）上。
	picture := block(true, 6, bytes.Repeat([]byte{9}, 12))
	// 输出要过 playCacheMinValidBytes（1024 字节）的完整性门槛，音频段给足长度
	audio := bytes.Repeat([]byte{0x5A}, 2000)

	src := filepath.Join(t.TempDir(), "a.flac")
	dst := filepath.Join(t.TempDir(), "out.flac")
	raw := append(append(append([]byte("fLaC"), streaminfo...), picture...), audio...)
	if err := os.WriteFile(src, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	if !flacStripPictures(src, dst) {
		t.Fatal("合法 FLAC 应成功剥离封面块")
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(got, []byte("fLaC")) {
		t.Fatal("输出应以 fLaC 开头")
	}
	if bytes.Contains(got, picture[4:]) {
		t.Fatal("PICTURE 块应被剥掉")
	}
	if !bytes.Contains(got, audio) {
		t.Fatal("音频帧必须原样保留")
	}
	// 保留的最后一块要打上「最后一块」标记
	if got[4]&0x80 == 0 {
		t.Fatalf("最后保留块应置 0x80：%#x", got[4])
	}

	// 非 FLAC 头 → false
	bad := filepath.Join(t.TempDir(), "b.bin")
	if err := os.WriteFile(bad, []byte("NOTFLAC..."), 0o600); err != nil {
		t.Fatal(err)
	}
	if flacStripPictures(bad, dst) {
		t.Fatal("非 FLAC 文件应返回 false")
	}
	// 源不存在 → false
	if flacStripPictures(filepath.Join(t.TempDir(), "missing.flac"), dst) {
		t.Fatal("源文件不存在应返回 false")
	}
}

func TestFileIDsAndProcessIDs(t *testing.T) {
	// 两个平台的实现都只是取值（Windows 恒 -1），调用本身不该 panic
	uid, gid := sysids.ProcessIDs()
	if uid == 0 && gid == 0 && os.Getenv("GOOS_CHECK") != "" {
		t.Logf("uid/gid = %d/%d", uid, gid)
	}
	f, err := os.CreateTemp(t.TempDir(), "x")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = sysids.FileIDs(st)
}

func TestPlayCacheMp3FromNoFFmpegOrBadPath(t *testing.T) {
	// 没有 ffmpeg 时直接返回空串；有 ffmpeg 时坏路径也转不出文件，同样是空串
	if got := playCacheMp3From(filepath.Join(t.TempDir(), "a.flac"), filepath.Join(t.TempDir(), "missing.flac")); got != "" {
		t.Fatalf("不该产出缓存文件：%q", got)
	}
}

func TestIntakeTagTargetRejects(t *testing.T) {
	cases := []string{"", " ", ".", "./"}
	for _, p := range cases {
		if intakeTagTarget(p) {
			t.Fatalf("空/点路径必须拒绝：%q", p)
		}
	}
}
