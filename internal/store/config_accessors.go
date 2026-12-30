package store

// 配置只读访问器（CfgBool/CfgStr/MusicDirs…）：读取兼容 map 形态的配置快照。

import "strings"

func CfgBool(cfg Obj, key string) bool {
	v, _ := cfg[key].(bool)
	return v
}

func MusicDirs(cfg Obj) []string {
	var out []string
	switch v := cfg["music_dirs"].(type) {
	case []interface{}:
		for _, x := range v {
			if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
	case []string:
		out = v
	case string:
		// 老版本/手改配置可能把目录写成单个字符串，兼容一下免得目录"消失"。
		if strings.TrimSpace(v) != "" {
			out = []string{v}
			warnCfgType("music_dirs", "数组", "字符串")
		}
	}
	return out
}

func ExcludeDirs(cfg Obj) map[string]bool {
	m := map[string]bool{}
	switch v := cfg["exclude_dirs"].(type) {
	case []interface{}:
		for _, x := range v {
			if s, ok := x.(string); ok {
				m[s] = true
			}
		}
	case []string:
		for _, s := range v {
			m[s] = true
		}
	}
	return m
}
