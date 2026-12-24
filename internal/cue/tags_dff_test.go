package cue

// DFF 多 FILE 补标签：DFF 只支持 title/artist，其余字段（album/track/tracktotal 等）
// 必须按能力表裁剪跳过，不能整首写标签失败导致不改名。

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testMinimalDFF() []byte {
	chunk := func(id string, payload []byte) []byte {
		var b bytes.Buffer
		b.WriteString(id)
		_ = binary.Write(&b, binary.BigEndian, uint64(len(payload)))
		b.Write(payload)
		if len(payload)%2 == 1 {
			b.WriteByte(0)
		}
		return b.Bytes()
	}
	propBody := []byte("SND ")
	propBody = append(propBody, chunk("FS  ", []byte{0x00, 0x2B, 0x11, 0x00})...) // 2822400
	propBody = append(propBody, chunk("CHNL", []byte{0, 1, 0, 0, 0, 0})...)
	prop := chunk("PROP", propBody)
	dsd := chunk("DSD ", make([]byte, 8))
	total := 16 + len(prop) + len(dsd)
	var b bytes.Buffer
	b.WriteString("FRM8")
	_ = binary.Write(&b, binary.BigEndian, uint64(total-12))
	b.WriteString("DSD ")
	b.Write(prop)
	b.Write(dsd)
	return b.Bytes()
}

func TestTagAndRenameDFFSkipsUnsupportedFields(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"a.dff", "b.dff"} {
		if err := os.WriteFile(filepath.Join(dir, n), testMinimalDFF(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sh := &Sheet{
		Album:  "专辑",
		Artist: "歌手",
		File:   "a.dff",
		Groups: []Group{{File: "a.dff", Start: 0, Count: 1}, {File: "b.dff", Start: 1, Count: 1}},
		Tracks: []Track{
			{No: 1, Title: "第一首", Start: 0},
			{No: 2, Title: "第二首", Start: 0},
		},
	}
	res, err := TagAndRename(sh, dir, TagOptions{})
	if err != nil {
		t.Fatalf("DFF 补标签不应整批失败：%v", err)
	}
	if len(res) != 2 {
		t.Fatalf("应处理 2 轨，实际 %d", len(res))
	}
	for i, r := range res {
		if r.Err != "" {
			t.Fatalf("第 %d 轨不应失败：%s", r.No, r.Err)
		}
		wantBase := "0" + string(rune('1'+i)) + " - " + sh.Tracks[i].Title + ".dff"
		if filepath.Base(r.New) != wantBase {
			t.Fatalf("第 %d 轨应按「曲号 - 歌名.dff」改名，实际 %s", r.No, filepath.Base(r.New))
		}
		if r.Note == "" || !strings.Contains(r.Note, "tracktotal") || !strings.Contains(r.Note, "album") {
			t.Fatalf("第 %d 轨应提示跳过的字段，实际 Note=%q", r.No, r.Note)
		}
		if _, err := os.Stat(r.New); err != nil {
			t.Fatalf("改名后的文件不存在：%v", err)
		}
	}
	// 过滤后的更新表只保留 title/artist：不再出现 DFF 不支持的字段。
	updates, skipped := filterTagUpdates(".dff", trackTagUpdates(sh, sh.Tracks[0]))
	if len(updates) != 2 || updates["title"] != "第一首" || updates["artist"] != "歌手" {
		t.Fatalf("DFF 过滤后应只剩 title/artist：%v", updates)
	}
	for _, k := range []string{"album", "albumartist", "track", "tracktotal"} {
		found := false
		for _, s := range skipped {
			if s == k {
				found = true
			}
		}
		if !found {
			t.Fatalf("应跳过字段 %s，实际 skipped=%v", k, skipped)
		}
	}
	// 可写格式不裁剪：FLAC 的自定义字段 tracktotal 仍保留。
	full, fullSkipped := filterTagUpdates(".flac", trackTagUpdates(sh, sh.Tracks[0]))
	if len(fullSkipped) != 0 || full["tracktotal"] != "2" || full["album"] != "专辑" {
		t.Fatalf("FLAC 不应裁剪字段：updates=%v skipped=%v", full, fullSkipped)
	}
}
