package store

import "testing"

func TestValidateConfigPatch(t *testing.T) {
	valid := t.TempDir()
	current := ConfigFromObj(Obj{
		"music_dirs":           []any{valid},
		"allowed_symlink_dirs": []any{},
	})

	if err := ValidateConfigPatch(Obj{}, current); err != nil {
		t.Fatalf("空补丁不应校验失败：%v", err)
	}

	// 显式提交空列表必须能被校验器看到并拒绝清空已有目录。
	if err := ValidateConfigPatch(Obj{"music_dirs": []any{}}, current); err == nil || err.Code != "music_dirs_empty" {
		t.Fatalf("清空已有目录应返回 music_dirs_empty，实际 %v", err)
	}

	if err := ValidateConfigPatch(Obj{"listen_port": float64(70000)}, current); err == nil || err.Code != "port_range_invalid" {
		t.Fatalf("非法端口应返回 port_range_invalid，实际 %v", err)
	}

	good := Obj{
		"music_dirs":           []any{valid, t.TempDir()},
		"allowed_symlink_dirs": []any{valid},
		"listen_port":          float64(8080),
	}
	if err := ValidateConfigPatch(good, current); err != nil {
		t.Fatalf("合法补丁不应校验失败：%v", err)
	}

	err := ValidateConfigPatch(Obj{"allowed_symlink_dirs": []any{"/"}}, current)
	if err == nil || err.Code != "allowed_symlink_dir_invalid" {
		t.Fatalf("软链白名单根目录应被拒绝，实际 %v", err)
	}
	if err.Params["path"] != "/" {
		t.Fatalf("错误参数应带路径：%#v", err.Params)
	}
}

func TestValidateConfigPatchOrganizeRoot(t *testing.T) {
	current := ConfigFromObj(Obj{})
	relative := Obj{"organize": map[string]any{"root": "relative/lib"}}
	if err := ValidateConfigPatch(relative, current); err == nil || err.Code != "config_root_path_invalid" {
		t.Fatalf("相对 root 必须从原始请求拒绝，实际 %v", err)
	}
	root := t.TempDir()
	ok := Obj{"organize": map[string]any{"root": root}}
	if err := ValidateConfigPatch(ok, current); err != nil {
		t.Fatalf("合法 root 不应校验失败：%v", err)
	}
}
