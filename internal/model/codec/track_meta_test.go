package codec_test

import (
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestTrackMetaProjectsTypedFields(t *testing.T) {
	tr := codec.TrackFromObj(map[string]any{
		"name": "01 晴天 - 周杰伦.flac", "title": "晴天", "artist": "周杰伦",
		"album": "叶惠美", "duration": 269.5,
	})
	want := core.TrackMeta{
		Name: "01 晴天 - 周杰伦.flac", Title: "晴天", Artist: "周杰伦",
		Album: "叶惠美", Duration: 269.5,
	}
	if got := tr.Meta(); got != want {
		t.Fatalf("Track.Meta()=%+v，期望 %+v", got, want)
	}
}
