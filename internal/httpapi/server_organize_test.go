package httpapi

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
)

func TestOutcomeResponseCarriesNoteCodes(t *testing.T) {
	one := outcomeResponse(organize.Outcome{
		Status: organize.ExecSkipped,
		Note:   "源文件已不存在：no such file",
		Notes: []organize.NotePart{{
			Text: "源文件已不存在：no such file", Code: "organize_source_missing",
			Params: core.Obj{"detail": "no such file"},
		}},
	})
	if one["note_code"] != "organize_source_missing" || one["note_params"] == nil {
		t.Fatalf("single note = %#v", one)
	}

	many := outcomeResponse(organize.Outcome{
		Status: organize.ExecPlaced,
		Note:   "歌词没复制 封面已存在",
		Notes: []organize.NotePart{
			{Text: "歌词没复制", Code: "organize_lyric_copy_failed", Params: core.Obj{"detail": "denied"}},
			{Text: "封面已存在", Code: "organize_cover_exists"},
		},
	})
	parts, ok := many["note_parts"].([]interface{})
	if !ok || len(parts) != 2 {
		t.Fatalf("note_parts = %#v", many["note_parts"])
	}
	first, ok := parts[0].(core.Obj)
	if !ok || first["note_code"] != "organize_lyric_copy_failed" || first["text"] != "歌词没复制" {
		t.Fatalf("first part = %#v", parts[0])
	}
}
