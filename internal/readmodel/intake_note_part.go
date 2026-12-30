package readmodel

import "github.com/fanyan1026/MusicLibDoc/internal/model"

// IntakeNotePartView 是最近入库条目里的一段结构化备注。
type IntakeNotePartView struct {
	NoteCode   string           `json:"note_code"`
	Text       string           `json:"text"`
	NoteParams model.NoteParams `json:"note_params,omitempty"`
}
