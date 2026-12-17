package store

import "testing"

func TestAuthorizedPathsParsing(t *testing.T) {
	t.Setenv("TRIM_DATA_ACCESSIBLE_PATHS", "/vol1/1000/音乐:/vol2/music:,relative:/vol1/1000/影视")
	got := AuthorizedPaths()
	if len(got) != 3 {
		t.Fatalf("应保留 3 个绝对路径（丢弃空项与相对路径），实际 %v", got)
	}
	if got[0] != "/vol1/1000/音乐" || got[1] != "/vol2/music" || got[2] != "/vol1/1000/影视" {
		t.Fatalf("路径解析不符合预期：%v", got)
	}
}

func TestAuthorizedPathsEmpty(t *testing.T) {
	t.Setenv("TRIM_DATA_ACCESSIBLE_PATHS", "")
	if got := AuthorizedPaths(); len(got) != 0 {
		t.Fatalf("空变量应返回空列表，实际 %v", got)
	}
}
