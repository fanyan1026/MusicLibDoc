package store

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestValidateDBShapeRejectsEmptyObject(t *testing.T) {
	if err := validateDBShape(core.Obj{}); err == nil {
		t.Fatalf("空对象必须判为损坏，不能当成空曲库")
	}
}

func TestValidateDBShapeRejectsMissingTracks(t *testing.T) {
	db := core.Obj{"updated": float64(1), "stats": core.Obj{}}
	if err := validateDBShape(db); err == nil {
		t.Fatalf("缺少 tracks 顶层键必须判为损坏")
	}
}

func TestValidateDBShapeAcceptsEmptyTrackSet(t *testing.T) {
	db := core.Obj{"updated": float64(0), "tracks": core.Obj{}}
	if err := validateDBShape(db); err != nil {
		t.Fatalf("合法的空曲库应被接受：%v", err)
	}
}
