package tagio

import (
	"os"
	"path/filepath"
	"testing"
)

func FuzzReadAndValidate(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte("fLaC"))
	f.Add([]byte("ID3\x03\x00\x00\x00\x00\x00\x00"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			t.Skip()
		}
		path := filepath.Join(t.TempDir(), "input.flac")
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		_, _ = Read(path)
		_ = Validate(path)
	})
}
