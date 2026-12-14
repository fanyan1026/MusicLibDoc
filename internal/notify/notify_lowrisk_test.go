package notify

// 收件人列表里的显示名不该被当成地址；尖括号取地址，纯名字丢弃。

import "testing"

func TestSplitNotifyListKeepsDisplayNamesOut(t *testing.T) {
	got := SplitNotifyList("张三 <zs@x.com>, 李四 lisi@x.com; bob@x.com")
	want := []string{"zs@x.com", "lisi@x.com", "bob@x.com"}
	if len(got) != len(want) {
		t.Fatalf("SplitNotifyList=%v，期望 %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("第 %d 个 = %q，期望 %q（全量 %v）", i, got[i], want[i], got)
		}
	}
}

func TestSplitNotifyListIgnoresBareNames(t *testing.T) {
	if got := SplitNotifyList("运维组"); len(got) != 0 {
		t.Fatalf("纯名字不该变成收件人：%v", got)
	}
}
