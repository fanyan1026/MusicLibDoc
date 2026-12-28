package filetx

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func swapOps(t *testing.T, mutate func(*ops)) {
	t.Helper()
	orig := fileOps
	t.Cleanup(func() { fileOps = orig })
	mutate(&fileOps)
}

func stageEntries(t *testing.T, dir string) []string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		if strings.Contains(e.Name(), ".mldtmp-") {
			out = append(out, e.Name())
		}
	}
	return out
}

func TestWriteFileReplacesAndCleansTemp(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(dst, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(dst, []byte("new content"), Options{Mode: 0o644, SyncDir: true}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "new content" {
		t.Fatalf("内容不正确：%q err=%v", got, err)
	}
	if left := stageEntries(t, dir); len(left) != 0 {
		t.Fatalf("发布后不应残留临时文件：%v", left)
	}
}

func TestWriteFileNoReplaceRefusesExisting(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(dst, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := WriteFile(dst, []byte("new"), Options{NoReplace: true})
	if err == nil {
		t.Fatal("NoReplace 遇到已有目标应失败")
	}
	got, _ := os.ReadFile(dst)
	if string(got) != "keep" {
		t.Fatalf("失败不应覆盖原文件：%q", got)
	}
	if left := stageEntries(t, dir); len(left) != 0 {
		t.Fatalf("失败后临时文件应清理：%v", left)
	}
}

func TestWriteFileFailureAtEveryStepKeepsOriginalAndCleansTemp(t *testing.T) {
	sentinel := errors.New("injected")
	cases := []struct {
		name string
		hook func(*ops)
	}{
		{"write", func(o *ops) { o.write = func(*os.File, []byte) (int, error) { return 0, sentinel } }},
		{"sync", func(o *ops) { o.sync = func(*os.File) error { return sentinel } }},
		{"close", func(o *ops) {
			o.close = func(f *os.File) error {
				_ = f.Close()
				return sentinel
			}
		}},
		{"rename", func(o *ops) { o.renameRetry = func(string, string) error { return sentinel } }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			swapOps(t, tc.hook)
			dir := t.TempDir()
			dst := filepath.Join(dir, "song.lrc")
			if err := os.WriteFile(dst, []byte("original"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := WriteFile(dst, []byte("new"), Options{}); !errors.Is(err, sentinel) {
				t.Fatalf("应返回注入错误：%v", err)
			}
			got, _ := os.ReadFile(dst)
			if string(got) != "original" {
				t.Fatalf("失败后原文件必须保持不变：%q", got)
			}
			if left := stageEntries(t, dir); len(left) != 0 {
				t.Fatalf("失败后应清理临时文件：%v", left)
			}
		})
	}
}

func TestWriteFileVerifyAndPrepareFailure(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(dst, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	verr := errors.New("verify failed")
	if err := WriteFile(dst, []byte("new"), Options{Verify: func(p string) error {
		if b, _ := os.ReadFile(p); string(b) != "new" {
			t.Fatalf("Verify 应看到完整临时内容：%q", b)
		}
		return verr
	}}); !errors.Is(err, verr) {
		t.Fatalf("校验失败应中止发布：%v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "original" {
		t.Fatalf("校验失败不应覆盖原文件：%q", got)
	}

	perr := errors.New("prepare failed")
	if err := WriteFile(dst, []byte("new"), Options{Prepare: func(stage, target string) error {
		if filepath.Clean(target) != filepath.Clean(dst) {
			t.Fatalf("Prepare 目标不对：%s", target)
		}
		return perr
	}}); !errors.Is(err, perr) {
		t.Fatalf("Prepare 失败应中止发布：%v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "original" {
		t.Fatalf("Prepare 失败不应覆盖原文件：%q", got)
	}
	if left := stageEntries(t, dir); len(left) != 0 {
		t.Fatalf("失败后临时文件应清理：%v", left)
	}
}

func TestWriteStreamCallbackFailureCleansTemp(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "song.flac")
	if err := os.WriteFile(dst, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	sentinel := errors.New("stream aborted")
	err := WriteStream(dst, func(w io.Writer) error {
		_, _ = w.Write([]byte("partial"))
		return sentinel
	}, Options{TempPattern: ".ldtmp-*"})
	if !errors.Is(err, sentinel) {
		t.Fatalf("应返回流回调错误：%v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "original" {
		t.Fatalf("流写入失败不应覆盖原文件：%q", got)
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".ldtmp-") {
			t.Fatalf("流写入失败后应清理临时文件：%s", e.Name())
		}
	}
}

func TestWriteFileChmodStrictAndBestEffort(t *testing.T) {
	eperm := errors.New("chmod not supported")
	swapOps(t, func(o *ops) { o.chmod = func(*os.File, os.FileMode) error { return eperm } })
	dir := t.TempDir()
	dst := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(dst, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(dst, []byte("new"), Options{Mode: 0o644}); !errors.Is(err, eperm) {
		t.Fatalf("严格模式 chmod 失败应中止：%v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "original" {
		t.Fatalf("chmod 失败不应覆盖原文件：%q", got)
	}
	if err := WriteFile(dst, []byte("new"), Options{Mode: 0o644, ModeBestEffort: true}); err != nil {
		t.Fatalf("尽力而为模式应忽略 chmod 失败：%v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "new" {
		t.Fatalf("内容应已发布：%q", got)
	}
	if left := stageEntries(t, dir); len(left) != 0 {
		t.Fatalf("临时文件应清理：%v", left)
	}
}

func TestStagedLifecycleGuards(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "song.lrc")
	st, err := NewStage(dst, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Abort()
	if err := st.Publish(); err == nil {
		t.Fatal("未关闭文件不能发布")
	}
	if _, err := st.Write([]byte("data")); err != nil {
		t.Fatal(err)
	}
	if err := st.Sync(); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Write([]byte("x")); err == nil {
		t.Fatal("已关闭文件不能继续写")
	}
	if err := st.Publish(); err != nil {
		t.Fatal(err)
	}
	if err := st.Publish(); err == nil {
		t.Fatal("同一 staged 文件不能发布两次")
	}
	st.Abort() // 发布后 Abort 不得删除目标
	if got, err := os.ReadFile(dst); err != nil || string(got) != "data" {
		t.Fatalf("发布后目标应保留：%q err=%v", got, err)
	}
}
