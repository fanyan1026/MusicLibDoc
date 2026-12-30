package coverlib

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 读音频失败只记短 TTL：60 秒内不重复解析，过期后（权限恢复等）重新尝试。
func TestEnsureEmbeddedCoverRetriesAfterReadFailureTTL(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	audioPath := filepath.Join(t.TempDir(), "a.mp3")
	if err := os.WriteFile(audioPath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldRead := readAudioForCover
	defer func() {
		readAudioForCover = oldRead
		coverReadFailed.Range(func(k, _ interface{}) bool {
			coverReadFailed.Delete(k)
			return true
		})
	}()

	calls := 0
	readAudioForCover = func(string) (*media.AudioInfo, error) {
		calls++
		return nil, errors.New("permission denied")
	}
	tr := model.Track{ID: "t4", Path: audioPath}

	if got := ensureEmbeddedCoverFromAudio(tr); got != "" {
		t.Fatalf("读音频失败应返回空，got %q", got)
	}
	if calls != 1 {
		t.Fatalf("首次失败应尝试一次，calls=%d", calls)
	}
	if got := ensureEmbeddedCoverFromAudio(tr); got != "" || calls != 1 {
		t.Fatalf("60 秒内不应重试，calls=%d got=%q", calls, got)
	}

	// 模拟 TTL 过期（不必真等 60 秒）。
	st, err := os.Stat(audioPath)
	if err != nil {
		t.Fatal(err)
	}
	key := audioPath + "\x00" + strconv.FormatInt(st.ModTime().UnixNano(), 10)
	coverReadFailed.Store(key, time.Now().Add(-2*time.Minute).UnixNano())
	if got := ensureEmbeddedCoverFromAudio(tr); got != "" || calls != 2 {
		t.Fatalf("TTL 过期后应重试，calls=%d got=%q", calls, got)
	}
}

// 父目录不可读导致 os.Stat 本身失败时，也必须记 60 秒 TTL，
// 否则整库不可读时每次视图构建都会对每首音频重复解析。
func TestEnsureEmbeddedCoverTTLWithoutStat(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	// 父目录不存在 → os.Stat 直接失败。
	audioPath := filepath.Join(t.TempDir(), "no-such-dir", "a.mp3")
	oldRead := readAudioForCover
	defer func() {
		readAudioForCover = oldRead
		coverReadFailed.Range(func(k, _ interface{}) bool {
			coverReadFailed.Delete(k)
			return true
		})
	}()
	calls := 0
	readAudioForCover = func(string) (*media.AudioInfo, error) {
		calls++
		return nil, errors.New("permission denied")
	}
	tr := model.Track{ID: "t5", Path: audioPath}

	if got := ensureEmbeddedCoverFromAudio(tr); got != "" || calls != 1 {
		t.Fatalf("首次失败应尝试一次，calls=%d got=%q", calls, got)
	}
	if got := ensureEmbeddedCoverFromAudio(tr); got != "" || calls != 1 {
		t.Fatalf("stat 失败时 60 秒内也不应重试，calls=%d got=%q", calls, got)
	}
	key := audioPath + "\x00stat"
	coverReadFailed.Store(key, time.Now().Add(-2*time.Minute).UnixNano())
	if got := ensureEmbeddedCoverFromAudio(tr); got != "" || calls != 2 {
		t.Fatalf("TTL 过期后应重试，calls=%d got=%q", calls, got)
	}
}
