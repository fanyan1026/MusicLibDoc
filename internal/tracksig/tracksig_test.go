package tracksig

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func TestSigMtimeIntAndMatches(t *testing.T) {
	if _, ok := SigMtimeInt(json.Number("abc")); ok {
		t.Fatal("非法 json.Number 不应通过")
	}
	nano := int64(1700000000123456789)
	if !SigMtimeMatches(float64(nano), nano) {
		t.Fatal("JSON float64 纳秒应与同精度当前纳秒匹配")
	}
	sec := nano / int64(time.Second)
	if !SigMtimeMatches(float64(sec), nano) {
		t.Fatal("旧秒级签名应匹配同一秒")
	}
	if SigMtimeMatches(float64(sec-1), nano) || SigMtimeMatches(int64(0), nano) {
		t.Fatal("不同秒或零值不应匹配")
	}
}

func TestLegacySigMatchesAndSecondsDowngrade(t *testing.T) {
	nano := int64(1700000000123456789)
	sec := nano / int64(time.Second)
	old := []interface{}{
		[]interface{}{float64(100), float64(sec)},
		[]interface{}{float64(50), float64(sec), "md5"},
		"rules",
		"1.8.38",
	}
	cur := []interface{}{
		[]interface{}{int64(100), nano},
		[]interface{}{int64(50), nano, "md5"},
		"rules",
		"1.8.38",
	}
	if !LegacySigMatches(old, cur) {
		t.Fatal("同秒、同大小、同规则与 MD5 的旧签名应匹配")
	}
	cur[3] = "1.8.39"
	if LegacySigMatches(old, cur) {
		t.Fatal("规则版本变化不应匹配")
	}
	got, ok := LegacySecondsSig([]interface{}{
		[]interface{}{int64(100), nano},
		[]interface{}{int64(50), int64(0), "md5"},
		"rules",
		"1.8.38",
	})
	if !ok {
		t.Fatal("应能反推旧秒级签名")
	}
	arr := got.([]interface{})
	if arr[0].([]interface{})[1].(int64) != sec || arr[1].([]interface{})[1].(int64) != 0 {
		t.Fatalf("秒级反推结果异常: %v", arr)
	}
}

func TestSigKeyStoredAndSameSigNormalizeNumbers(t *testing.T) {
	a := []interface{}{[]interface{}{int64(100), int64(1700000000123456789)}, []interface{}{int64(0), int64(0), ""}, "rules", "1.8.38"}
	b := []interface{}{[]interface{}{float64(100), float64(1700000000123456789)}, []interface{}{float64(0), float64(0), ""}, "rules", "1.8.38"}
	if !SameSig(a, b) {
		t.Fatal("int64 与 float64 的等价签名应 SameSig")
	}
	if SigKey(a) != SigKey(b) {
		t.Fatalf("SigKey 未归一: %q vs %q", SigKey(a), SigKey(b))
	}
	if !SigMatchesStored(SigKey(a), b) {
		t.Fatal("规范 JSON 键应匹配")
	}
	if !SigMatchesStored(fmt.Sprint(a), a) {
		t.Fatal("旧版 fmt.Sprint 文本应兼容匹配")
	}
	if SigMatchesStored("", a) {
		t.Fatal("空基线不应匹配")
	}
}
