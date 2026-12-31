package app

import "testing"

func TestBuildAlbumIndexSupportsTypedAndDecodedLists(t *testing.T) {
	libMap := map[string]any{
		"albums": []map[string]any{{"id": "a1", "name": "一"}, {"id": "a2", "name": "二"}, {"name": "无编号"}},
	}
	idx := buildAlbumIndex(libMap)
	if len(idx) != 2 || idx["a1"]["name"] != "一" || idx["a2"]["name"] != "二" {
		t.Fatalf("[]map 索引异常: %#v", idx)
	}

	libAny := map[string]any{
		"albums": []any{
			map[string]any{"id": "b1", "name": "甲"},
			"ignored",
			map[string]any{"id": "b2", "name": "乙"},
		},
	}
	idxAny := buildAlbumIndex(libAny)
	if len(idxAny) != 2 || idxAny["b1"]["name"] != "甲" || idxAny["b2"]["name"] != "乙" {
		t.Fatalf("[]any 索引异常: %#v", idxAny)
	}
	if got := buildAlbumIndex(map[string]any{"albums": []any{nil}}); len(got) != 0 {
		t.Fatalf("nil 专辑项应忽略: %#v", got)
	}
}
