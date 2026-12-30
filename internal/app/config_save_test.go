package app

import "testing"

func TestSameStringList(t *testing.T) {
	base := []interface{}{"a", "b", "c"}
	cases := []struct {
		name   string
		a, b   interface{}
		expect bool
	}{
		{"顺序无关", base, []string{"c", "a", "b", "b"}, false},
		{"完全相同", base, []interface{}{"a", "b", "c"}, true},
		{"有空格", []interface{}{" a ", "b"}, []string{"a", " b"}, true},
		{"少一项", base, []interface{}{"a", "b"}, false},
		{"多一项", []interface{}{"a"}, []interface{}{"a", "b"}, false},
		{"两边都空", nil, []interface{}{}, true},
		{"空串被忽略", []interface{}{"", "a"}, []interface{}{"a"}, true},
		{"顺序不同但内容同", []interface{}{"x", "y"}, []interface{}{"y", "x"}, true},
	}
	for _, c := range cases {
		if got := sameStringList(c.a, c.b); got != c.expect {
			t.Fatalf("%s：got %v want %v", c.name, got, c.expect)
		}
	}
}
