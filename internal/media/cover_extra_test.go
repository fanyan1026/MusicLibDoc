package media_test

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/media"
)

func TestWriteCoverFileAtomicConcurrentWritesStayIntact(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cover.jpg")
	data := bytes.Repeat([]byte{0x5a}, 64*1024)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- media.WriteCoverFileAtomic(path, data)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("并发写封面失败：%v", err)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatal("并发写入后封面内容不完整")
	}
	leftover, err := filepath.Glob(path + ".*.tmp")
	if err != nil {
		t.Fatal(err)
	}
	if len(leftover) != 0 {
		t.Fatalf("不应残留临时文件：%v", leftover)
	}
}
