package repo

// 曲目行与 map[string]any 之间的编解码。从 repo_sqlite_schema.go 拆出：schema 文件
// 只留建表/迁移，单文件行数与职责都收窄。

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func encodeTrackRow(tkey string, rec map[string]any) ([]interface{}, error) {
	extra := make(map[string]any, len(rec))
	for k, v := range rec {
		extra[k] = v
	}
	args := make([]interface{}, len(trackColumns))
	for i, col := range trackColumns {
		if col.name == "tkey" {
			args[i] = tkey
			continue
		}
		if col.name == "extra_json" {
			continue
		}
		if col.name == "lossless_level" {
			args[i] = losslessLevel(rec)
			continue
		}
		if col.name == "search_norm" {
			// 检索列由 Go 侧算（Unicode 大小写折叠），不接受记录里同名键。
			args[i] = searchNormText(rec)
			continue
		}
		if col.name == "search_public_norm" {
			// 访客检索列不含 path，避免通过搜索命中数反推曲库绝对路径。
			args[i] = searchPublicNormText(rec)
			continue
		}
		v, ok := extra[col.name]
		if !ok {
			continue
		}
		if f, stored := encodeTrackCol(col, v); stored {
			args[i] = f
			delete(extra, col.name)
		}
	}
	b, err := json.Marshal(extra)
	if err != nil {
		return nil, err
	}
	args[len(trackColumns)-1] = string(b)
	return args, nil
}

func encodeTrackCol(col trackColumn, v interface{}) (interface{}, bool) {
	if col.kind == trackColText {
		s, ok := v.(string)
		return s, ok
	}
	f, ok := jsonNumber(v)
	return f, ok
}

func jsonNumber(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case int32:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	}
	return 0, false
}

func trackRowPointers(vals []interface{}) []interface{} {
	ptrs := make([]interface{}, len(vals))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	return ptrs
}

// scanTrackRow 读取一行规范化曲目并还原成与旧 JSON 加载一致的 map[string]any。
func scanTrackRow(rows *sql.Rows) (string, map[string]any, error) {
	vals := make([]interface{}, len(trackColumns))
	if err := rows.Scan(trackRowPointers(vals)...); err != nil {
		return "", nil, err
	}
	rec := map[string]any{}
	tkey := ""
	for i, col := range trackColumns {
		if col.name == "tkey" {
			tkey, _ = vals[i].(string)
			break
		}
	}
	if raw, ok := vals[len(vals)-1].(string); ok && raw != "" && raw != "{}" {
		if err := json.Unmarshal([]byte(raw), &rec); err != nil {
			return tkey, nil, err
		}
	}
	for i, col := range trackColumns {
		if col.name == "tkey" {
			continue
		}
		if vals[i] == nil || col.name == "extra_json" || col.name == "lossless_level" || col.name == "search_norm" || col.name == "search_public_norm" {
			continue
		}
		if col.kind == trackColText {
			if s, ok := vals[i].(string); ok {
				rec[col.name] = s
			}
			continue
		}
		if f, ok := decodeDBFloat(vals[i]); ok {
			rec[col.name] = f
		}
	}
	return tkey, rec, nil
}

func decodeDBFloat(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int64:
		return float64(x), true
	case []byte:
		var f float64
		_, err := fmt.Sscan(string(x), &f)
		return f, err == nil
	}
	return 0, false
}

// losslessLevel 从曲目记录提取无损检测结论，写入独立列供 SQL 筛选；
// 列只是投影，不改变 extra_json 里的原始 lossless/issues 字段。
func losslessLevel(rec map[string]any) string {
	if lm, ok := rec["lossless"].(map[string]any); ok {
		if lv := strings.ToLower(strings.TrimSpace(core.Str(lm["level"]))); lv != "" {
			return lv
		}
	}
	if issues, ok := rec["issues"].([]interface{}); ok {
		for _, item := range issues {
			if m, ok := item.(map[string]any); ok && core.Str(m["code"]) == "fake_lossless" {
				return "fake"
			}
		}
	}
	if issues, ok := rec["issues"].([]map[string]any); ok {
		for _, m := range issues {
			if core.Str(m["code"]) == "fake_lossless" {
				return "fake"
			}
		}
	}
	return ""
}
