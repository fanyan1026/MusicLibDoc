package app

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
)

func appManual(t *testing.T, id string) fix.Manual {
	t.Helper()
	tr, ok := library.Tracks.GetTrack(id)
	if !ok {
		t.Fatalf("曲库里找不到 %s", id)
	}
	if m := fix.ManualOf(&tr); m != nil {
		return *m
	}
	return fix.Manual{}
}
