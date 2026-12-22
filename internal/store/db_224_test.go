package store

import (
	"testing"
)

func TestValidateDBShapeRejectsEmptyObject(t *testing.T) {
	if err := validateDBShape(map[string]any{}); err == nil {
		t.Fatalf("空对象必须判为损坏，不能当成空曲库")
	}
}

func TestValidateDBShapeRejectsMissingTracks(t *testing.T) {
	db := map[string]any{"updated": float64(1), "stats": map[string]any{}}
	if err := validateDBShape(db); err == nil {
		t.Fatalf("缺少 tracks 顶层键必须判为损坏")
	}
}

func TestValidateDBShapeAcceptsEmptyTrackSet(t *testing.T) {
	db := map[string]any{"updated": float64(0), "tracks": map[string]any{}}
	if err := validateDBShape(db); err != nil {
		t.Fatalf("合法的空曲库应被接受：%v", err)
	}
}
