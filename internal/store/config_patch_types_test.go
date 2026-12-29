package store

import "testing"

func TestConfigPatchPointerFieldsAndValidation(t *testing.T) {
	valid := t.TempDir()
	current := ConfigFromObj(Obj{
		"music_dirs":           []any{valid},
		"allowed_symlink_dirs": []any{},
	})

	empty := NewConfigPatch(Obj{})
	if !empty.Empty() || empty.MusicDirs != nil || empty.ListenPort != nil {
		t.Fatalf("空请求不应产生已提交字段：%+v", empty)
	}

	// 显式提交空列表与未提交必须能区分，并由统一 Validate 拒绝清空已有目录。
	clear := NewConfigPatch(Obj{"music_dirs": []any{}})
	if clear.MusicDirs == nil || len(*clear.MusicDirs) != 0 {
		t.Fatalf("显式空 music_dirs 应保留指针语义：%+v", clear.MusicDirs)
	}
	if err := clear.Validate(current); err == nil || err.Code != "music_dirs_empty" {
		t.Fatalf("清空已有目录应返回 music_dirs_empty，实际 %v", err)
	}

	badPort := NewConfigPatch(Obj{"listen_port": float64(70000)})
	if badPort.ListenPort == nil || *badPort.ListenPort != 70000 {
		t.Fatalf("listen_port 应解析为指针字段：%+v", badPort.ListenPort)
	}
	if err := badPort.Validate(current); err == nil || err.Code != "port_range_invalid" {
		t.Fatalf("非法端口应返回 port_range_invalid，实际 %v", err)
	}

	good := NewConfigPatch(Obj{
		"music_dirs":           []any{valid, t.TempDir()},
		"allowed_symlink_dirs": []any{valid},
		"listen_port":          float64(8080),
	})
	if err := good.Validate(current); err != nil {
		t.Fatalf("合法补丁不应校验失败：%v", err)
	}
	if good.ListenPort == nil || *good.ListenPort != 8080 {
		t.Fatalf("合法端口应保留：%+v", good.ListenPort)
	}

	badSymlink := NewConfigPatch(Obj{"allowed_symlink_dirs": []any{"/"}})
	err := badSymlink.Validate(current)
	if err == nil || err.Code != "allowed_symlink_dir_invalid" {
		t.Fatalf("软链白名单根目录应被拒绝，实际 %v", err)
	}
	if err.Params["path"] != "/" {
		t.Fatalf("错误参数应带路径：%#v", err.Params)
	}
}

func TestConfigPatchValidateOrganizeRoot(t *testing.T) {
	current := ConfigFromObj(Obj{})
	// 相对路径由清洗器按历史行为丢弃，不进入 typed 字段。
	relative := NewConfigPatch(Obj{"organize": map[string]any{"root": "relative/lib"}})
	if relative.OrganizeRoot != nil {
		t.Fatalf("非法相对路径不应进入已校验字段：%q", *relative.OrganizeRoot)
	}
	// 合法绝对路径保留为指针并可通过校验。
	root := t.TempDir()
	ok := NewConfigPatch(Obj{"organize": map[string]any{"root": root}})
	if ok.OrganizeRoot == nil || *ok.OrganizeRoot != root {
		t.Fatalf("合法 root 应进入 typed 字段：%+v", ok.OrganizeRoot)
	}
	if err := ok.Validate(current); err != nil {
		t.Fatalf("合法 root 不应校验失败：%v", err)
	}
	rel := "relative"
	if err := (&ConfigPatch{OrganizeRoot: &rel}).Validate(current); err == nil || err.Code != "config_root_path_invalid" {
		t.Fatalf("相对 root 应被统一根目录校验拒绝，实际 %v", err)
	}
}
