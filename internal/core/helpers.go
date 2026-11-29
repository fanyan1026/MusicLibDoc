package core

// 本文件集中存放原先散落在 main 包各处的通用取值函数。
// 实现逐字保持不变，main 包通过薄包装委托到这里，避免算法层各自复制一份。

import (
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"strings"
)

func NumOr(v interface{}, def float64) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case json.Number:
		f, _ := x.Float64()
		return f
	}
	return def
}

func Str(v interface{}) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return ""
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1e15 {
			return strconv.FormatInt(int64(x), 10)
		}
		return strings.TrimSuffix(strings.TrimSuffix(fmt.Sprintf("%.2f", x), "0"), ".")
	case bool:
		if x {
			return "true"
		}
		return "false"
	default:
		return fmt.Sprintf("%v", x)
	}
}

func OrDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func CfgStr(cfg Obj, key string) string {
	v, _ := cfg[key].(string)
	return v
}

func CfgInt(cfg Obj, key string) int {
	switch v := cfg[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case json.Number:
		n, _ := v.Int64()
		return int(n)
	}
	return 0
}

func ParseStringList(v interface{}) []string {
	var out []string
	switch x := v.(type) {
	case []interface{}:
		for _, i := range x {
			if s, ok := i.(string); ok {
				out = append(out, s)
			}
		}
	case []string:
		out = x
	case string:
		if x != "" {
			out = []string{x}
		}
	}
	return out
}

func LrcNameOf(p string) string {
	if p == "" {
		return ""
	}
	return filepath.Base(p)
}

func MathRound(v float64, n int) float64 {
	pow := 1.0
	for i := 0; i < n; i++ {
		pow *= 10
	}
	return float64(int(v*pow+0.5)) / pow
}
