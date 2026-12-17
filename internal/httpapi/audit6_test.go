package httpapi

import (
	"os"
	"path/filepath"
	"testing"
)

// FILE 名对不上时，只有目录内恰有一个候选音频才允许回退（审计第六份 major 1）。
func TestFindCueAudioOnlyFallbackWhenUnique(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "CDImage.wav")
	b := filepath.Join(dir, "another.flac")
	os.WriteFile(a, []byte("x"), 0o644)
	if got := findCueAudio(dir, "CDImage.flac"); got != a {
		t.Fatalf("唯一候选时应回退到它: %v", got)
	}
	if err := os.WriteFile(b, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := findCueAudio(dir, "CDImage.flac"); got != "" {
		t.Fatalf("多个候选且 FILE 对不上时必须拒绝，实际: %v", got)
	}
	if got := findCueAudio(dir, "another.flac"); got != b {
		t.Fatalf("精确匹配不受影响: %v", got)
	}
	if got := findCueAudio(dir, "ANOTHER.FLAC"); got != b {
		t.Fatalf("大小写不敏感匹配: %v", got)
	}
	if got := findCueAudio(t.TempDir(), "x.flac"); got != "" {
		t.Fatal("空目录应返回空")
	}
}

// FILE 写成带目录的路径（CD1/track.flac、Windows 反斜杠）时也能对上（审计第七份 minor 3）。
func TestFindCueAudioMatchesBasename(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "track.wav")
	b := filepath.Join(dir, "other.flac")
	os.WriteFile(a, []byte("x"), 0o644)
	os.WriteFile(b, []byte("x"), 0o644)
	for _, want := range []string{"CD1/track.wav", `CD1\\track.wav`, "CD1/sub/track.wav"} {
		if got := findCueAudio(dir, want); got != a {
			t.Fatalf("%q 应按文件名匹配到 %v，实际 %v", want, a, got)
		}
	}
}
