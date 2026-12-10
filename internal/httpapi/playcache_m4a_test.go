package httpapi

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func mp4Box(typ string, parts ...[]byte) []byte {
	body := bytes.Join(parts, nil)
	out := make([]byte, 8, 8+len(body))
	binary.BigEndian.PutUint32(out[0:4], uint32(len(out)+len(body)))
	copy(out[4:8], typ)
	return append(out, body...)
}

func mp4STCO(offset uint32) []byte {
	body := make([]byte, 12)
	binary.BigEndian.PutUint32(body[4:8], 1)
	binary.BigEndian.PutUint32(body[8:12], offset)
	return mp4Box("stco", body)
}

func faststartFixture() ([]byte, uint32, int) {
	ftyp := mp4Box("ftyp", []byte("M4A "))
	payload := []byte("AUDIO-DATA-FOR-FASTSTART-TEST")
	mdat := mp4Box("mdat", payload)
	offset := uint32(len(ftyp) + 8)
	stco := mp4STCO(offset)
	moov := mp4Box("moov", mp4Box("trak", mp4Box("mdia", mp4Box("minf", mp4Box("stbl", stco)))))
	data := append(append(append([]byte(nil), ftyp...), mdat...), moov...)
	return data, offset, len(moov)
}

func TestStreamM4AFaststartRearrangesAndPatches(t *testing.T) {
	data, oldOffset, moovLen := faststartFixture()
	srcPath := filepath.Join(t.TempDir(), "tail-moov.m4a")
	if err := os.WriteFile(srcPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	src, err := os.Open(srcPath)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()

	var out bytes.Buffer
	changed, err := streamM4AFaststart(src, &out)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("moov 位于 mdat 之后时应发生重排")
	}
	got := out.Bytes()
	if bytes.Index(got, []byte("moov")) > bytes.Index(got, []byte("mdat")) {
		t.Fatal("重排后 moov 应位于 mdat 之前")
	}
	moovPos := bytes.Index(got, []byte("moov")) - 4
	stcoBody := bytes.Index(got[moovPos:], []byte("stco")) + moovPos + 4
	if stcoBody < 4 || stcoBody+12 > len(got) {
		t.Fatal("重排后找不到 stco")
	}
	gotOffset := binary.BigEndian.Uint32(got[stcoBody+8 : stcoBody+12])
	if gotOffset != oldOffset+uint32(moovLen) {
		t.Fatalf("chunk 偏移未按 moov 长度修正：old=%d got=%d want=%d", oldOffset, gotOffset, oldOffset+uint32(moovLen))
	}
	if !bytes.Contains(got, []byte("AUDIO-DATA-FOR-FASTSTART-TEST")) {
		t.Fatal("重排后 mdat 正文丢失")
	}
}

func TestStreamM4AFaststartAlreadyFastIsNoop(t *testing.T) {
	ftyp := mp4Box("ftyp", []byte("M4A "))
	moov := mp4Box("moov", mp4Box("trak", mp4Box("mdia", mp4Box("minf", mp4Box("stbl", mp4STCO(0))))))
	mdat := mp4Box("mdat", []byte("AUDIO"))
	data := bytes.Join([][]byte{ftyp, moov, mdat}, nil)
	p := filepath.Join(t.TempDir(), "fast.m4a")
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	src, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	var out bytes.Buffer
	changed, err := streamM4AFaststart(src, &out)
	if err != nil {
		t.Fatal(err)
	}
	if changed || out.Len() != 0 {
		t.Fatal("本来就是 faststart 的文件不应生成缓存")
	}
}

// 构建函数解锁后到 ServeAudio os.Open 之间，文件没有任何引用；只靠 keep 只保护
// 发起方那一轮 GC，并发请求的 GC 仍可能删掉它。这里固定「刚构建的缓存不许被
// 任何一轮 GC 删除」。
func TestPlayCacheFreshSurvivesGCWithoutKeep(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	dir := filepath.Join(store.DataDir(), "playcache")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	oldPath := filepath.Join(dir, "old.nopic.flac")
	freshPath := filepath.Join(dir, "fresh.mp3")
	sizes := map[string]int64{
		oldPath:   int64(200 * 1024 * 1024),
		freshPath: int64(400 * 1024 * 1024),
	}
	for path, size := range sizes {
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Truncate(size); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	oldTime := time.Now().Add(-time.Hour)
	if err := os.Chtimes(oldPath, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	markPlayCacheFresh(freshPath)
	defer func() {
		playCacheFreshMu.Lock()
		delete(playCacheFresh, filepath.Clean(freshPath))
		playCacheFreshMu.Unlock()
	}()
	if !playCacheRecentlyBuilt(freshPath) {
		t.Fatal("刚登记的缓存应处于新鲜期")
	}
	// 600MiB 超过上限，删掉 200MiB 后仍在 350MiB 水位之上：没有新鲜度保护时
	// 第二个候选（本次要 os.Open 的文件）会被删掉。
	freed, saved := PlayCacheGCKeep("")
	if freed != 1 || saved != sizes[oldPath] {
		t.Fatalf("GC freed=%d saved=%d，应只删掉那个旧文件", freed, saved)
	}
	if _, err := os.Stat(freshPath); err != nil {
		t.Fatalf("新鲜期内未被 keep 点名的缓存被 GC 删除：%v", err)
	}
}

func TestPlayCacheFreshExpires(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.mp3")
	markPlayCacheFresh(p)
	defer func() {
		playCacheFreshMu.Lock()
		delete(playCacheFresh, filepath.Clean(p))
		playCacheFreshMu.Unlock()
	}()
	if !playCacheRecentlyBuilt(p) {
		t.Fatal("刚登记应判定为新鲜")
	}
	playCacheFreshMu.Lock()
	playCacheFresh[filepath.Clean(p)] = time.Now().Add(-playCacheFreshTTL - time.Second)
	playCacheFreshMu.Unlock()
	if playCacheRecentlyBuilt(p) {
		t.Fatal("超过 TTL 后不应再算新鲜")
	}
}
