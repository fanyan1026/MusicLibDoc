package scan

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

// 同一秒内、大小相同的重写必须被签名识别为变化（mtime 纳秒精度）。
func TestSignaturesDistinguishNanoMtime(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "a.mp3")
	if err := os.WriteFile(audio, []byte("aaaa"), 0o600); err != nil {
		t.Fatal(err)
	}
	t1 := time.Unix(1700000000, 100000000)
	if err := os.Chtimes(audio, t1, t1); err != nil {
		t.Fatal(err)
	}
	s1 := AudioSig(audio)
	t2 := t1.Add(300 * time.Millisecond)
	if err := os.Chtimes(audio, t2, t2); err != nil {
		t.Fatal(err)
	}
	s2 := AudioSig(audio)
	if s1[0] != s2[0] || s1[1] == s2[1] {
		t.Fatalf("同秒不同纳秒的 mtime 应产生不同签名：%v vs %v", s1, s2)
	}

	lrc := filepath.Join(dir, "a.lrc")
	if err := os.WriteFile(lrc, []byte("[00:01.00]AAAA"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(lrc, t1, t1); err != nil {
		t.Fatal(err)
	}
	first := LrcSigArr(lrc)
	old := map[string]any{"lrc_path": lrc, "sig": []interface{}{0, first}}
	if err := os.WriteFile(lrc, []byte("[00:01.00]BBBB"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(lrc, t2, t2); err != nil {
		t.Fatal(err)
	}
	next := LrcSigArrCached(lrc, codec.TrackFromObj(old))
	if first[2] == next[2] {
		t.Fatalf("同秒同大小改写歌词后不应复用旧 MD5：%v vs %v", first, next)
	}
}
