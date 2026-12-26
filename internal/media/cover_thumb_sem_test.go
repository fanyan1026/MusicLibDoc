package media

import (
	"bytes"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func makeCoverThumbTestJPEG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// 解码槽位占满时 finishCoverThumb 应直接回退原图，释放槽位后恢复生成。
func TestFinishCoverThumbFallsBackWhenDecodeSlotsFull(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "cover.jpg")
	dst := filepath.Join(dir, "thumb.jpg")
	if err := os.WriteFile(src, makeCoverThumbTestJPEG(t, 800, 600), 0o600); err != nil {
		t.Fatal(err)
	}
	held := 0
	defer func() {
		for held > 0 {
			<-coverDecodeSem
			held--
		}
	}()
	coverDecodeSem <- struct{}{}
	held++
	coverDecodeSem <- struct{}{}
	held++

	if finishCoverThumb(src, dst, CoverThumbWidth) {
		t.Fatal("解码槽位已满时应回退原图")
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatal("回退时不应写出缩略图缓存")
	}

	<-coverDecodeSem
	held--
	if !finishCoverThumb(src, dst, CoverThumbWidth) {
		t.Fatal("释放一个解码槽位后应能生成缩略图")
	}
	if len(coverDecodeSem) != 1 {
		t.Fatalf("缩略图返回后应只剩预先占用的 1 个槽位，实际 %d", len(coverDecodeSem))
	}
	<-coverDecodeSem
	held--
	if len(coverDecodeSem) != 0 {
		t.Fatalf("所有槽位释放后占用应为 0，实际 %d", len(coverDecodeSem))
	}
}

// 并发源图读取槽位占满时 finishCoverThumb 应直接回退，不把 25MB 源图读进内存。
func TestFinishCoverThumbFallsBackWhenReadSlotsFull(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "cover.jpg")
	dst := filepath.Join(dir, "thumb.jpg")
	if err := os.WriteFile(src, makeCoverThumbTestJPEG(t, 800, 600), 0o600); err != nil {
		t.Fatal(err)
	}
	held := 0
	defer func() {
		for held > 0 {
			<-coverReadSem
			held--
		}
	}()
	for i := 0; i < cap(coverReadSem); i++ {
		coverReadSem <- struct{}{}
		held++
	}
	if finishCoverThumb(src, dst, CoverThumbWidth) {
		t.Fatal("读取槽位已满时应回退原图")
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatal("回退时不应写出缩略图缓存")
	}
	<-coverReadSem
	held--
	if !finishCoverThumb(src, dst, CoverThumbWidth) {
		t.Fatal("释放一个读取槽位后应能生成缩略图")
	}
	if len(coverReadSem) != cap(coverReadSem)-1 {
		t.Fatalf("缩略图返回后读取槽位应释放，实际占用 %d", len(coverReadSem))
	}
}

// 缩略图解码槽位必须在写缓存前释放：写缓存被锁住时，解码槽位不应继续被占着。
func TestFinishCoverThumbReleasesDecodeSlotBeforeCacheWrite(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "cover.jpg")
	dst := filepath.Join(dir, "thumb.jpg")
	if err := os.WriteFile(src, makeCoverThumbTestJPEG(t, 3000, 2000), 0o600); err != nil {
		t.Fatal(err)
	}
	held := 1
	coverDecodeSem <- struct{}{}
	defer func() {
		for held > 0 {
			<-coverDecodeSem
			held--
		}
	}()
	coverStoreMu.Lock()
	locked := true
	defer func() {
		if locked {
			coverStoreMu.Unlock()
		}
	}()

	done := make(chan bool, 1)
	go func() { done <- finishCoverThumb(src, dst, CoverThumbWidth) }()
	waitLen := func(want int) bool {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if len(coverDecodeSem) == want {
				return true
			}
			runtime.Gosched()
		}
		return false
	}
	if !waitLen(2) {
		t.Fatal("缩略图解码未按预期占用解码槽位")
	}
	if !waitLen(1) {
		t.Fatal("解码完成后应释放槽位，不能占着槽位等待写缓存")
	}
	select {
	case ok := <-done:
		t.Fatalf("写缓存被 coverStoreMu 阻塞时不应提前返回：%v", ok)
	default:
	}

	coverStoreMu.Unlock()
	locked = false
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("释放写缓存锁后应生成缩略图成功")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("释放写缓存锁后缩略图生成未返回")
	}
	<-coverDecodeSem
	held--
	if len(coverDecodeSem) != 0 {
		t.Fatalf("缩略图完成后解码槽位应全部释放，实际占用 %d", len(coverDecodeSem))
	}
}
