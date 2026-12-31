package media

import (
	_ "embed"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
)

// 固定 fixture 由 ffmpeg 生成：0.5 秒静音音频 + 64x64 红色 JPEG。
// 用 go:embed 读入，测试不再额外打开仓库外路径。
//
//go:embed testdata/tone.mp3
var mp3Fixture []byte

//go:embed testdata/tone.flac
var flacFixture []byte

//go:embed testdata/tone.m4a
var m4aFixture []byte

//go:embed testdata/cover.jpg
var coverFixture []byte

func lookFFprobe() (string, error) {
	if p := os.Getenv(envkeys.FFprobePath); p != "" {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	return exec.LookPath("ffprobe")
}

func TestWriteAudioTagsRoundTrip(t *testing.T) {
	cases := []struct {
		name string
		ext  string
		data []byte
	}{
		{"mp3", ".mp3", mp3Fixture},
		{"flac", ".flac", flacFixture},
		{"m4a", ".m4a", m4aFixture},
		{"wav", ".wav", minimalWAV()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "song"+tc.ext)
			if err := os.WriteFile(path, tc.data, 0o600); err != nil {
				t.Fatal(err)
			}
			lyrics := "[00:01.00]第一句\n[00:02.00]第二句"
			err := WriteAudioTagsWithCover(path, map[string]string{
				"title": "晴天", "artist": "周杰伦", "album": "七里香", "album_artist": "专辑艺人",
				"track": "7", "disc": "1", "year": "2024", "genre": "流行",
			}, coverFixture, &lyrics, true)
			if err != nil {
				t.Fatal(err)
			}
			info, err := ReadAudio(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Title != "晴天" || info.Artist != "周杰伦" || info.Album != "七里香" ||
				info.AlbumArtist != "专辑艺人" || info.Track != "7" || info.Disc != "1" ||
				info.Year != "2024" || info.Genre != "流行" {
				t.Fatalf("标签回读不符: title=%q artist=%q album=%q albumartist=%q track=%q disc=%q year=%q genre=%q",
					info.Title, info.Artist, info.Album, info.AlbumArtist,
					info.Track, info.Disc, info.Year, info.Genre)
			}
			if len(info.Lyrics) == 0 || !strings.Contains(info.Lyrics[0].Text, "第一句") {
				t.Fatalf("歌词回读不符: %+v", info.Lyrics)
			}
			if len(info.Cover) == 0 {
				t.Fatal("封面未写入或未回读")
			}

			if ffprobe, err := lookFFprobe(); err == nil {
				out, err := exec.Command(ffprobe, "-v", "error", "-show_entries",
					"format_tags=title,artist,album", "-of", "default=noprint_wrappers=1", path).CombinedOutput()
				if err != nil {
					t.Fatalf("ffprobe 读取失败: %v\n%s", err, out)
				}
				// FLAC 的 VorbisComment 会被 ffprobe 输出成 TAG:TITLE=...，
				// 而 MP3/M4A 是小写 title=...；统一按小写比较，别把格式差异当写失败。
				text := strings.ToLower(string(out))
				for _, want := range []string{"title=晴天", "artist=周杰伦", "album=七里香"} {
					if !strings.Contains(text, want) {
						t.Fatalf("ffprobe 未读到 %q:\n%s", want, text)
					}
				}
			} else {
				t.Log("ffprobe 不在 PATH，跳过外部读取校验")
			}
			if t.Failed() {
				t.Logf("失败文件保留在 %s", path)
			}
		})
	}
}

func TestWriteAudioTagsRejectsUnknownFormat(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "song.wma")
	if err := os.WriteFile(path, []byte("RIFF"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteAudioTags(path, nil, nil, false); err == nil {
		t.Fatal("未知格式应拒绝写入")
	} else if !strings.Contains(err.Error(), "暂不支持") {
		t.Fatalf("错误信息不符: %v", err)
	}
}
