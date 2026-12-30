package httpapi

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
)

func TestOutcomeResponseCarriesNoteCodes(t *testing.T) {
	one := app.New().Intake.OutcomeResponse(organize.Outcome{
		Status: organize.ExecSkipped,
		Note:   "源文件已不存在：no such file",
		Notes: []organize.NotePart{{
			Text: "源文件已不存在：no such file", Code: "organize_source_missing",
			Params: map[string]any{"detail": "no such file"},
		}},
	})
	if one.NoteCode == nil || *one.NoteCode != "organize_source_missing" || len(one.NoteParams) == 0 {
		t.Fatalf("single note = %#v", one)
	}

	many := app.New().Intake.OutcomeResponse(organize.Outcome{
		Status: organize.ExecPlaced,
		Note:   "歌词没复制 封面已存在",
		Notes: []organize.NotePart{
			{Text: "歌词没复制", Code: "organize_lyric_copy_failed", Params: map[string]any{"detail": "denied"}},
			{Text: "封面已存在", Code: "organize_cover_exists"},
		},
	})
	if len(many.NoteParts) != 2 {
		t.Fatalf("note_parts = %#v", many.NoteParts)
	}
	first := many.NoteParts[0]
	if first.NoteCode != "organize_lyric_copy_failed" || first.Text != "歌词没复制" {
		t.Fatalf("first part = %#v", first)
	}
}
