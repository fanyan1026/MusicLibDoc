package core

// 本文件集中存放原先散落在 main 包各处的通用取值函数。
// 实现逐字保持不变，main 包通过薄包装委托到这里，避免算法层各自复制一份。

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"unicode/utf8"
)

// songKeyBracketRe 匹配歌名里的括注，如 (Taylor's Version)。
var songKeyBracketRe = regexp.MustCompile(`[（(\[【][^）)\]】]*[）)\]】]`)

// TruncateUTF8Bytes 按字节上限截断字符串，但只在 UTF-8 rune 边界上切，
// 避免把中文/emoji 切坏产生 U+FFFD；超限时补省略号。
func TruncateUTF8Bytes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// VerifySongKey 去掉 (Taylor's Version) 这类括注再归一。
// 归一规则见 NormKey，保持与历史曲库索引兼容。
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
func CopyObj(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

// CloneObj 递归深拷贝并保持与 JSON 往返一致的通用类型形态（map[string]interface{}、
// []interface{}、float64），这样调用方按 []interface{} 解包的快照/摘要行为不变。
// 以前用 JSON 往返实现，全量扫描复用曲目和状态快照每次都走一遍编解码，
// 是 CPU 毛刺与临时垃圾的重要来源；这里直接复制常见容器，强类型容器才走 JSON 兜底。
func CloneObj(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	return cloneJSONValue(src).(map[string]any)
}

func cloneJSONValue(v interface{}) interface{} {
	switch x := v.(type) {
	case nil:
		return nil
	case map[string]any:
		return cloneObjMap(x)
	case []interface{}:
		return cloneAnySlice(x)
	case []map[string]any:
		return cloneObjSlice(x)
	case []string:
		return cloneStringSlice(x)
	case map[string]string:
		return cloneStringMap(x)
	case string, bool, float64:
		return x
	}
	if f, ok := jsonFloat(v); ok {
		return f
	}
	return jsonNormalize(v)
}

func cloneObjMap(src map[string]any) interface{} {
	if src == nil {
		return nil
	}
	out := make(map[string]any, len(src))
	for k, item := range src {
		out[k] = cloneJSONValue(item)
	}
	return out
}

func cloneAnySlice(src []interface{}) interface{} {
	if src == nil {
		return nil
	}
	out := make([]interface{}, len(src))
	for i, item := range src {
		out[i] = cloneJSONValue(item)
	}
	return out
}

func cloneObjSlice(src []map[string]any) interface{} {
	if src == nil {
		return nil
	}
	out := make([]interface{}, len(src))
	for i, item := range src {
		out[i] = cloneJSONValue(item)
	}
	return out
}

func cloneStringSlice(src []string) interface{} {
	if src == nil {
		return nil
	}
	out := make([]interface{}, len(src))
	for i, item := range src {
		out[i] = item
	}
	return out
}

func cloneStringMap(src map[string]string) interface{} {
	if src == nil {
		return nil
	}
	out := make(map[string]any, len(src))
	for k, item := range src {
		out[k] = item
	}
	return out
}

// jsonFloat 把 Go 数值类型归一成 JSON 解码得到的 float64。
func jsonFloat(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case int:
		return float64(x), true
	case int8:
		return float64(x), true
	case int16:
		return float64(x), true
	case int32:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint:
		return float64(x), true
	case uint8:
		return float64(x), true
	case uint16:
		return float64(x), true
	case uint32:
		return float64(x), true
	case uint64:
		return float64(x), true
	case float32:
		return float64(x), true
	}
	return 0, false
}

// jsonNormalize 处理不常见的强类型容器/结构体（[]int、map[string]int、
// time.Time、[]byte），走一次 JSON 往返保持与旧实现完全一致的结果形态。
func jsonNormalize(v interface{}) interface{} {
	b, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out interface{}
	if json.Unmarshal(b, &out) == nil {
		return out
	}
	return v
}

// SamePath 判断两个已清理路径是否指向同一位置。Windows 按大小写不敏感比较；
// Unix 先精确比较，仅当仅大小写不同且两边都存在、指向同一文件（CIFS/exFAT
// 等大小写不敏感挂载）时视为同一路径。不对任意不同名路径做 SameFile，避免把
// 硬链接误判为同一路径条目。
func SamePath(a, b string) bool {
	ca, cb := filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	if ca == cb {
		return true
	}
	if !strings.EqualFold(ca, cb) {
		return false
	}
	return sameExistingFile(ca, cb)
}

func sameExistingFile(a, b string) bool {
	ia, ea := os.Stat(a)
	ib, eb := os.Stat(b)
	return ea == nil && eb == nil && os.SameFile(ia, ib)
}

// AbsEqual 比较两个路径是否指向同一位置：绝对化后复用 SamePath 的平台语义。
func AbsEqual(a, b string) bool {
	pa, _ := filepath.Abs(a)
	pb, _ := filepath.Abs(b)
	return SamePath(pa, pb)
}

// PathHasPrefix 判断 path 是否严格位于 dir 之下（不包含相等）。Windows 按
// 大小写不敏感比较；Unix 精确分隔前缀之外，仅当大小写变体经 SameFile 确认
// 命中同一目录（大小写不敏感挂载）时才接受。
func PathHasPrefix(path, dir string) bool {
	cp, cd := filepath.Clean(path), filepath.Clean(dir)
	if cp == cd {
		return false
	}
	sep := string(os.PathSeparator)
	prefix := cd
	if !strings.HasSuffix(prefix, sep) {
		prefix += sep
	}
	if strings.HasPrefix(cp, prefix) {
		return true
	}
	if runtime.GOOS == "windows" {
		return strings.HasPrefix(strings.ToLower(cp), strings.ToLower(prefix))
	}
	pp := strings.Split(cp, sep)
	dp := strings.Split(cd, sep)
	if len(pp) <= len(dp) {
		return false
	}
	for i := range dp {
		if !strings.EqualFold(pp[i], dp[i]) {
			return false
		}
	}
	ancestor := strings.Join(pp[:len(dp)], sep)
	return sameExistingFile(ancestor, cd)
}

func NumOr(v interface{}, def float64) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case int32:
		return float64(x)
	case float32:
		return float64(x)
	case uint64:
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

func CfgStr(cfg map[string]any, key string) string {
	v, _ := cfg[key].(string)
	return v
}

func CfgInt(cfg map[string]any, key string) int {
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
	// 用 math.Round：int(v*pow+0.5) 对负数会向零取整，超大值还会溢出。
	return math.Round(v*pow) / pow
}

// Truthy 把配置里的开关值归一成布尔：true、"true"/"1"/"yes"/"on"（忽略大小写
// 与首尾空白）、非零数字为真。全仓配置布尔必须走同一口径。
func Truthy(v interface{}) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		return s == "true" || s == "1" || s == "yes" || s == "on"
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

// Contains 报告 list 里是否有 v。albummeta 与 jobs 以前各写了一份逐字相同的
// 版本，合并到这里，避免两处各自演化。
func Contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// Version 是程序版本号的唯一来源；main / notify / httpapi 都以别名的形式引用。
const Version = "2.3.22"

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
