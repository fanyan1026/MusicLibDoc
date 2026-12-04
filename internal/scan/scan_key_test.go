package scan

import "testing"

func TestStripTrackPrefixAndVersion(t *testing.T) {
	cases := map[string]string{
		"01 - 晴天": "晴天",
		"01.晴天":   "晴天",
		"晴天":      "晴天",
	}
	for in, want := range cases {
		if got := stripTrackPrefix(in); got != want {
			t.Errorf("stripTrackPrefix(%q)=%q，应为 %q", in, got, want)
		}
	}
	if got := stripVersionSuffix("晴天 (Live)"); got != "晴天" {
		t.Errorf("stripVersionSuffix=%q", got)
	}
	if got := stripVersionSuffix("晴天 [Remix]"); got != "晴天" {
		t.Errorf("stripVersionSuffix=%q", got)
	}
}

func TestSongKeyNormalizes(t *testing.T) {
	a := songKey("01 - 晴天 (Live)")
	b := songKey("晴天")
	if a == "" || a != b {
		t.Fatalf("songKey 应把音轨号与版本后缀归一: %q vs %q", a, b)
	}
}

func TestLyricFingerprint(t *testing.T) {
	a := lyricFingerprint("[00:01.00]第一句\n[00:02.00]第二句\n[00:03.00]第三句")
	b := lyricFingerprint("[00:01.00]第一句\n[00:02.00]第二句\n[00:03.00]第三句")
	if a == "" || a != b {
		t.Fatalf("同一歌词指纹应稳定: %q vs %q", a, b)
	}
	if lyricFingerprint("[00:01.00]只有一句") != "" {
		t.Fatal("少于三句应返回空指纹")
	}
}
