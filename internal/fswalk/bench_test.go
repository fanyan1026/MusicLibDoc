package fswalk

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func BenchmarkWalk1000x10(b *testing.B) {
	root := b.TempDir()
	for i := 0; i < 1000; i++ {
		dir := filepath.Join(root, "album-"+strconv.Itoa(i))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			b.Fatal(err)
		}
		for j := 0; j < 10; j++ {
			name := filepath.Join(dir, "track-"+strconv.Itoa(j)+".flac")
			if err := os.WriteFile(name, []byte("x"), 0o600); err != nil {
				b.Fatal(err)
			}
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dirs, files := 0, 0
		err := Walk(root, Options{
			OnDir: func(Entry) error { dirs++; return nil },
			OnFile: func(Entry) error {
				files++
				return nil
			},
		})
		if err != nil {
			b.Fatal(err)
		}
		if dirs != 1001 || files != 10000 {
			b.Fatalf("dirs=%d files=%d", dirs, files)
		}
	}
}
