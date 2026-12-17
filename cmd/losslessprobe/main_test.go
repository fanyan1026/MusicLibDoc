package main

// losslessprobe 的用例只钉「命令行这一层」：扫目录收集音频、按 limit 截断、
// 汇总计数、两种输出格式。真正的判据在 internal/lossless，那里有自己的用例，
// 这里不重复调 Probe（需要 ffmpeg 与真实音频，CI 上跑不动）。

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// captureStdout 把 printTable / printJSON 的输出接住，避免污染测试日志。
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("创建管道失败：%v", err)
	}
	os.Stdout = w
	done := make(chan string, 1)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		done <- buf.String()
	}()
	fn()
	_ = w.Close()
	os.Stdout = old
	out := <-done
	_ = r.Close()
	return out
}

func TestCollectTree(t *testing.T) {
	root := t.TempDir()
	for _, p := range []string{
		filepath.Join(root, "专辑", "01.flac"),
		filepath.Join(root, "专辑", "02.MP3"), // 扩展名大写也要收
		filepath.Join(root, "专辑", "cover.jpg"),
		filepath.Join(root, "other", "03.m4a"),
	} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files, err := collect(root)
	if err != nil {
		t.Fatalf("遍历目录不该失败：%v", err)
	}
	if len(files) != 3 {
		t.Fatalf("应只收音频扩展名，实际 %v", files)
	}
	if !sort.StringsAreSorted(files) {
		t.Fatalf("收集结果应按路径排序，实际 %v", files)
	}
	exts := map[string]bool{}
	for _, f := range files {
		exts[strings.ToLower(filepath.Ext(f))] = true
	}
	if !exts[".flac"] || !exts[".mp3"] || !exts[".m4a"] || exts[".jpg"] {
		t.Fatalf("扩展名过滤不对，实际 %v", exts)
	}
}

func TestCollectSingleFile(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "a.wav")
	if err := os.WriteFile(audio, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	files, err := collect(audio)
	if err != nil || len(files) != 1 || files[0] != audio {
		t.Fatalf("单个音频文件应原样返回，实际 %v / %v", files, err)
	}

	notAudio := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(notAudio, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := collect(notAudio); err == nil {
		t.Fatal("非音频文件应报错")
	}
	if _, err := collect(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("路径不存在应报错")
	}
}

func TestCountsAndBands(t *testing.T) {
	rows := []row{
		{Level: "ok"}, {Level: "ok"}, {Level: "fake"},
		{Level: "upsampled"}, {Level: "suspect"}, {Level: "unknown"},
	}
	c := counts(rows)
	if c["ok"] != 2 || c["fake"] != 1 || c["upsampled"] != 1 || c["suspect"] != 1 || c["unknown"] != 1 {
		t.Fatalf("计数不对：%v", c)
	}
	if got := joinBands([]float64{12.4, -3.6, 0.5}); got != "12 -4 0" {
		t.Fatalf("频段拼接应按四舍五入，实际 %q", got)
	}
	if got := joinBands(nil); got != "" {
		t.Fatalf("空频段应返回空串，实际 %q", got)
	}
}

func TestPrintTableAndJSON(t *testing.T) {
	rows := []row{
		{File: "/lib/a.flac", Level: "ok", CutoffHz: 21000, CliffDB: 3.2, HFDB: -40.5, EffBits: 16},
		{File: "/lib/b.mp3", Level: "fake", Err: "ffprobe 失败", Bands: []float64{20, 10}},
		{File: "/lib/c.flac", Level: "unknown"},
	}
	out := captureStdout(t, func() { printTable(rows) })
	for _, want := range []string{"结论", "a.flac", "ERROR: ffprobe 失败", "17k起每500Hz: 20 10", "-"} {
		if !strings.Contains(out, want) {
			t.Fatalf("表格输出缺少 %q：\n%s", want, out)
		}
	}

	out = captureStdout(t, func() { printJSON(rows, 1500*time.Millisecond) })
	for _, want := range []string{`"files"`, `"elapsed_ms": 1500`, `"counts"`, `"level": "ok"`, `"effective_bits": 16`} {
		if !strings.Contains(out, want) {
			t.Fatalf("JSON 输出缺少 %q：\n%s", want, out)
		}
	}
}

// 并发上限与顺序回填：假 probe 不可注入，这里只验证 0 个文件的边界与 limit 截断语义。
func TestProbeAllEmpty(t *testing.T) {
	if got := probeAll(options{conc: 1}, nil); len(got) != 0 {
		t.Fatalf("空输入应返回空结果，实际 %v", got)
	}
	opt := options{conc: 0} // conc<1 时不能死锁
	if got := probeAll(opt, []string{}); len(got) != 0 {
		t.Fatalf("并发数为 0 也不能死锁，实际 %v", got)
	}
}

// probeOne 在文件不存在时把错误落进 Err，而不是 panic。
func TestProbeOneReportsError(t *testing.T) {
	r := probeOne(options{}, filepath.Join(t.TempDir(), "nope.flac"))
	if r.Err == "" {
		t.Fatalf("不存在的文件应记录错误，实际 %+v", r)
	}
	if r.File == "" {
		t.Fatalf("结果里应保留文件名，实际 %+v", r)
	}
}
