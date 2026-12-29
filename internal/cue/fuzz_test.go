package cue

import "testing"

func FuzzParse(f *testing.F) {
	f.Add(`REM GENRE Rock
PERFORMER "Artist"
TITLE "Album"
FILE "album.flac" WAVE
  TRACK 01 AUDIO
    TITLE "Track 1"
    INDEX 01 00:00:00
  TRACK 02 AUDIO
    TITLE "Track 2"
    INDEX 01 03:12:20
`)
	f.Add("FILE \"a.flac\" WAVE\nTRACK 01 AUDIO\nINDEX 01 00:00:00\n")
	f.Add("TRACK 99 AUDIO\nINDEX 99 99:99:99\n")
	f.Add("")
	f.Fuzz(func(t *testing.T, text string) {
		sh, err := Parse(text)
		if err != nil {
			return
		}
		if sh == nil || len(sh.Tracks) == 0 {
			t.Fatalf("Parse 成功但缺少曲目: sheet=%v", sh)
		}
	})
}
