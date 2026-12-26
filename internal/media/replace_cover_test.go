package media

// 替换 FLAC 封面时，原本只有可替换封面块的文件不能把旧封面再插回来。

import (
	"bytes"
	"testing"
)

func TestFLACReplaceCoverDoesNotDuplicateFrontCover(t *testing.T) {
	oldCover := []byte("old-front-cover")
	newCover := []byte("new-front-cover")
	blocks := flacBlocks{
		{0, make([]byte, 34)}, // STREAMINFO
		{6, BuildPicture(oldCover)},
	}
	out := blocks.replaceCover(newCover)
	pics := 0
	for _, blk := range out {
		if blk.typ == 6 {
			pics++
			if !bytes.Equal(blk.body, BuildPicture(newCover)) {
				t.Fatalf("封面块应为新图，实际 %q", blk.body)
			}
		}
	}
	if pics != 1 {
		t.Fatalf("替换后应只有 1 个封面块，实际 %d 个", pics)
	}
}
