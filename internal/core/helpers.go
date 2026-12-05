package core

// 本文件集中存放原先散落在 main 包各处的通用取值函数。
// 实现逐字保持不变，main 包通过薄包装委托到这里，避免算法层各自复制一份。

import (
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// songKeyBracketRe 匹配歌名里的括注，如 (Taylor's Version)。
var songKeyBracketRe = regexp.MustCompile(`[（(\[【][^）)\]】]*[）)\]】]`)

// VerifySongKey 等价 verify._song_key：去掉 (Taylor's Version) 这类括注再归一。
// 归一规则见 NormKey，与老版 Python 实现一致。
func VerifySongKey(title string) string {
	base := songKeyBracketRe.ReplaceAllString(title, "")
	if k := NormKey(base); k != "" {
		return k
	}
	return NormKey(title)
}

// AsList 把 interface{} 归一成 []interface{}（JSON 解码后的数组），其余类型返回 nil。
func AsList(v interface{}) []interface{} {
	if l, ok := v.([]interface{}); ok {
		return l
	}
	return nil
}

// CopyObj 浅拷贝一条记录：读出去之后即使任务在改原记录，也不会撞 map 并发。
func CopyObj(src Obj) Obj {
	if src == nil {
		return nil
	}
	out := make(Obj, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

// CloneObj 用 JSON 往返做深拷贝；序列化失败时退回原对象。
func CloneObj(src Obj) Obj {
	b, err := json.Marshal(src)
	if err != nil {
		return src
	}
	var out Obj
	if json.Unmarshal(b, &out) == nil {
		return out
	}
	return src
}

// AbsEqual 比较两个路径是否指向同一位置（绝对化 + 大小写不敏感）。
func AbsEqual(a, b string) bool {
	pa, _ := filepath.Abs(a)
	pb, _ := filepath.Abs(b)
	return strings.EqualFold(pa, pb)
}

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

// Truthy 把配置里的开关值归一成布尔：true、"true"/"1"/"on"、非零数字为真。
func Truthy(v interface{}) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return strings.EqualFold(x, "true") || x == "1" || x == "on"
	case float64:
		return x != 0
	case int:
		return x != 0
	}
	return false
}

// ToAnySlice 把 []string 转成 JSON 友好的 []interface{}。
func ToAnySlice(list []string) []interface{} {
	out := make([]interface{}, 0, len(list))
	for _, s := range list {
		out = append(out, s)
	}
	return out
}

// Version 是程序版本号的唯一来源；main / notify / httpapi 都以别名的形式引用。
const Version = "2.3.08"

// LooksLikeImage 按文件头判断字节是否像 JPEG / PNG / GIF / WEBP。
func LooksLikeImage(b []byte) bool {
	if len(b) < 4 {
		return false
	}
	if string(b[:3]) == "\xff\xd8\xff" { // JPEG
		return true
	}
	if len(b) > 8 && string(b[1:4]) == "PNG" { // PNG
		return true
	}
	if string(b[:4]) == "GIF8" { // GIF
		return true
	}
	if len(b) > 12 && string(b[8:12]) == "WEBP" { // WEBP
		return true
	}
	return false
}
