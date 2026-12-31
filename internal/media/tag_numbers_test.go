package media

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTagTrackDiscCanonicalAndMatches(t *testing.T) {
	for in, want := range map[string]string{
		"07/12": "7/12", "3/0": "3", "3 / 12": "3/12", "3/ 12": "3/12",
		"007": "7", " 7 ": "7", "abc": "abc", "0": "0",
	} {
		if got := canonicalTagTrackDisc(in); got != want {
			t.Fatalf("canonicalTagTrackDisc(%q)=%q，期望 %q", in, got, want)
		}
	}
	for _, c := range []struct {
		want, got string
		ok        bool
	}{
		{"7/12", "7/12", true},
		{"7/12", "7/13", false},
		{"7/12", "8/12", false},
		{"3", "3/12", true}, // 写入不带总数时允许保留原总数
		{"3", "3", true},
		{"3/12", "3", false},
		{"abc", "abc", true},
		{"abc", "abd", false},
	} {
		if got := tagTrackDiscMatches(c.want, c.got); got != c.ok {
			t.Fatalf("tagTrackDiscMatches(%q,%q)=%v，期望 %v", c.want, c.got, got, c.ok)
		}
	}
}

func TestApplyVorbisCommentsCombinesSeparateTotals(t *testing.T) {
	info := &AudioInfo{}
	applyVorbisComments(info, []Comment{
		{Key: "TRACKNUMBER", Value: "02"},
		{Key: "TRACKTOTAL", Value: "12"},
		{Key: "DISCNUMBER", Value: "1"},
		{Key: "DISCTOTAL", Value: "2"},
	})
	if info.Track != "2/12" || info.Disc != "1/2" {
		t.Fatalf("分开存储的编号总数未合并：track=%q disc=%q", info.Track, info.Disc)
	}
	info = &AudioInfo{}
	applyVorbisComments(info, []Comment{
		{Key: "TRACKNUMBER", Value: "7/12"},
		{Key: "TOTALTRACKS", Value: "99"},
		{Key: "DISC", Value: "3/0"},
	})
	if info.Track != "7/12" || info.Disc != "3/0" {
		t.Fatalf("已有斜杠或总数为 0 的值不应被改写：track=%q disc=%q", info.Track, info.Disc)
	}
}

func TestWriteAudioTagsTrackDiscCanonicalRoundTrip(t *testing.T) {
	for _, fixture := range []string{"tone.flac", "tone.mp3", "tone.m4a"} {
		for _, tc := range []struct{ in, want string }{
			{"07/12", "7/12"}, {"3/0", "3"}, {"3 / 12", "3/12"}, {"3/ 12", "3/12"},
		} {
			data, err := os.ReadFile(filepath.Join("testdata", fixture))
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), fixture)
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := WriteAudioTags(path, map[string]string{"track": tc.in, "disc": tc.in}, nil, false); err != nil {
				t.Fatalf("%s 写入 track/disc=%q 失败：%v", fixture, tc.in, err)
			}
			info, err := ReadAudio(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Track != tc.want || info.Disc != tc.want {
				t.Fatalf("%s 回读 track/disc=%q/%q，期望 %q", fixture, info.Track, info.Disc, tc.want)
			}
		}
	}
}

func TestVerifyTagReadbackTrackDiscTolerance(t *testing.T) {
	plan := tagPlan{updates: map[string]string{"track": "3"}}
	if err := verifyTagReadback(&AudioInfo{Track: "3/12"}, plan); err != nil {
		t.Fatalf("写入不带总数时应允许回读保留原总数：%v", err)
	}
	plan.updates["track"] = "3/12"
	if err := verifyTagReadback(&AudioInfo{Track: "3"}, plan); err == nil {
		t.Fatal("写入带总数而回读缺少总数应报错")
	}
}
