package jobs

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func resetNotifiedFailures() {
	autoIngestNotifiedFailures = sync.Map{}
	ingestNotifiedPruneAt = time.Time{}
}

func TestNoteIngestFailureDedup(t *testing.T) {
	resetNotifiedFailures()
	path := filepath.Join(t.TempDir(), "a.flac")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	sig := integritySigOf(1, 100)
	if !noteIngestFailure(path, sig) {
		t.Fatal("首次失败应通知")
	}
	if noteIngestFailure(path, sig) {
		t.Fatal("同一指纹不应重复通知")
	}
	if !noteIngestFailure(path, integritySigOf(2, 200)) {
		t.Fatal("文件指纹变化后应重新通知")
	}
}

func TestPruneNotifiedFailures(t *testing.T) {
	resetNotifiedFailures()
	path := filepath.Join(t.TempDir(), "a.flac")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	sig := integritySigOf(st.Size(), st.ModTime().Unix())
	noteIngestFailure(path, sig)

	// 文件与指纹一致：记录保留。
	ingestNotifiedPruneAt = time.Time{}
	pruneNotifiedFailures()
	if _, ok := autoIngestNotifiedFailures.Load(path); !ok {
		t.Fatal("未改动的失败文件不应被清理")
	}

	// 指纹对不上（文件被改过）：记录清掉，下次失败可重新通知。
	autoIngestNotifiedFailures.Store(path, notifiedFailure{Sig: integritySigOf(st.Size()+1, st.ModTime().Unix())})
	ingestNotifiedPruneAt = time.Time{}
	pruneNotifiedFailures()
	if _, ok := autoIngestNotifiedFailures.Load(path); ok {
		t.Fatal("文件改动后应清掉失败记录")
	}

	// 文件删除：记录清掉。
	noteIngestFailure(path, sig)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	ingestNotifiedPruneAt = time.Time{}
	pruneNotifiedFailures()
	if _, ok := autoIngestNotifiedFailures.Load(path); ok {
		t.Fatal("文件删除后应清掉失败记录")
	}
}
