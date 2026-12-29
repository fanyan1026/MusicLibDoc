package app

import (
	"reflect"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestIntakeLibraryRootsFromTypedSnapshot(t *testing.T) {
	cfg := store.ConfigFromObj(store.Obj{
		"organize":   map[string]any{"root": "  /music/root  "},
		"music_dirs": []any{"/music/a", "   ", "/music/b"},
	})
	got := intakeLibraryRoots(cfg)
	want := []string{"/music/root", "/music/a", "/music/b"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("roots = %#v, want %#v", got, want)
	}
	if roots := intakeLibraryRoots(nil); roots != nil {
		t.Fatalf("nil snapshot roots = %#v, want nil", roots)
	}
}
