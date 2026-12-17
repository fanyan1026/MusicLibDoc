package media

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/tagio"
)

// 格式矩阵的第一层：扫描准入里的每种扩展名都必须有读取分发路径，
// 空文件也不能 panic，失败必须带 read_failed / unsupported_format 分类。
// 具体字段级读写由各格式的 roundtrip 测试覆盖。
func TestReadFormatMatrixHasTypedDispatch(t *testing.T) {
	for ext := range tagio.ScanExtensions() {
		t.Run(ext, func(t *testing.T) {
			assertReadEmptyFileTyped(t, ext)
		})
	}
	// 不参与扫描、但允许读取的容器也要有读取分发。
	for _, ext := range []string{".m4b", ".mp4"} {
		t.Run(ext, func(t *testing.T) {
			assertReadEmptyFileTyped(t, ext)
		})
	}
}

func assertReadEmptyFileTyped(t *testing.T, ext string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "empty"+ext)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := ReadAudio(path)
	if err == nil {
		t.Fatal("空文件不应被当成可解析的音频")
	}
	if kind := tagio.KindOf(err); kind != tagio.KindReadFailed && kind != tagio.KindUnsupportedFormat {
		t.Fatalf("读取失败未分类：%v（kind=%q）", err, kind)
	}
}

// 只读格式必须在写入预检就被拒绝，不能进入写文件阶段。
func TestWriteFormatMatrixRejectsReadOnly(t *testing.T) {
	for _, ext := range []string{".ogg", ".opus", ".oga", ".wma", ".asf"} {
		t.Run(ext, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "empty"+ext)
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			err := WriteAudioTags(path, map[string]string{"title": "x"}, nil, false)
			if tagio.KindOf(err) != tagio.KindUnsupportedFormat {
				t.Fatalf("%s 应在预检拒绝，实际 %v（kind=%q）", ext, err, tagio.KindOf(err))
			}
		})
	}
}

// M4B/MP4 不参与扫描，但允许读取和写入；不能因为扫描准入不包含它们
// 就在写入预检里误判为 unsupported_format。
func TestWriteFormatMatrixAllowsNonScanContainers(t *testing.T) {
	for _, ext := range []string{".m4b", ".mp4"} {
		t.Run(ext, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "empty"+ext)
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			err := WriteAudioTags(path, map[string]string{"title": "x"}, nil, false)
			if tagio.KindOf(err) == tagio.KindUnsupportedFormat {
				t.Fatalf("%s 不应被写入预检拒绝：%v", ext, err)
			}
			if tagio.KindOf(err) == "" {
				t.Fatalf("%s 空文件写入失败应带分类：%v", ext, err)
			}
		})
	}
}
