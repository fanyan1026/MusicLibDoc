package coverlib

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func TestEmbeddedCoverMemoRejectsDeletedFile(t *testing.T) {
	root := t.TempDir()
	audio := filepath.Join(root, "a.flac")
	if err := os.WriteFile(audio, []byte("not-audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(audio)
	if err != nil {
		t.Fatal(err)
	}
	statKey := audio + "\x00" + strconv.FormatInt(st.ModTime().UnixNano(), 10)
	stale := filepath.Join(root, "deleted.jpg")
	embeddedCoverMemo.Store(statKey, stale)
	t.Cleanup(ClearExistsCache)

	// 无效音频不会生成新封面，关键是绝不能直接返回 memo 里的已删除路径。
	if got := ensureEmbeddedCoverFromAudio(model.Track{Path: audio}); got == stale {
		t.Fatal("memo 中的文件已删除时不得继续返回旧路径")
	}
	embeddedCoverMemo.Store("memo-key", "memo-value")
	ClearExistsCache()
	if _, ok := embeddedCoverMemo.Load("memo-key"); ok {
		t.Fatal("ClearExistsCache 应同时清空 embeddedCoverMemo")
	}
}
