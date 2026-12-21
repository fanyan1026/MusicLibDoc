package app

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

type stubRepo struct{ rec core.Obj }

func (r stubRepo) List() []core.Obj { return []core.Obj{r.rec} }
func (r stubRepo) Get(id string) core.Obj {
	if core.Str(r.rec["id"]) == id {
		return core.CopyObj(r.rec)
	}
	return nil
}
func (r stubRepo) Each(fn func(core.Obj))                                 { fn(core.CopyObj(r.rec)) }
func (r stubRepo) SaveBatch(recs, bases []core.Obj) error                 { return nil }
func (r stubRepo) LrcPathOK(core.Obj) bool                                { return true }
func (r stubRepo) CurrentLrcPaths(extra *model.Library) map[string]string { return map[string]string{} }

func TestNewWithTracksInjectsRepository(t *testing.T) {
	svc := NewWithTracks(stubRepo{rec: core.Obj{"id": "t1", "name": "注入曲目"}})
	list := svc.Tracks(false)
	if len(list) != 1 || core.Str(list[0].(core.Obj)["name"]) != "注入曲目" {
		t.Fatalf("注入仓储未被使用：%v", list)
	}
	if svc.repo() == nil {
		t.Fatal("repo 不应为空")
	}
	if empty := NewWithTracks(nil); empty.repo() == nil {
		t.Fatal("nil 仓储应回退默认")
	}
}
