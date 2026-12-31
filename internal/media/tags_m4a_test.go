package media

import (
	"os"
	"path/filepath"
	"testing"
)

// M4A 的 trkn/disk 同时保存编号与总数；写后回读校验必须按相同格式比较，
// 不能把写入的 "7/12" 回读成 "7" 误判为写入失败。
func TestWriteAudioTagsM4ATrackDiscTotalRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "song.m4a")
	if err := os.WriteFile(path, m4aFixture, 0o600); err != nil {
		t.Fatal(err)
	}
	updates := map[string]string{"track": "7/12", "disc": "1/2"}
	if err := WriteAudioTags(path, updates, nil, false); err != nil {
		t.Fatalf("写入带总数的 M4A track/disc 失败：%v", err)
	}
	info, err := ReadAudio(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Track != "7/12" || info.Disc != "1/2" {
		t.Fatalf("回读 track/disc 不符：track=%q disc=%q", info.Track, info.Disc)
	}
}

// 总数为 0（旧文件常见）时只返回编号，避免显示成 "7/0"。
func TestReadM4ATrackDiscWithoutTotal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "song.m4a")
	if err := os.WriteFile(path, m4aFixture, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteAudioTags(path, map[string]string{"track": "7"}, nil, false); err != nil {
		t.Fatal(err)
	}
	info, err := ReadAudio(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Track != "7" {
		t.Fatalf("无总数时 track 应为 7，实际 %q", info.Track)
	}
}
