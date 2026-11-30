package core

import (
	"reflect"
	"sync"
	"testing"
)

// TestDictForCached 锁住地区字典只合成一次的行为：
// 之前 zhConvert 每次调用都会复制上万条目的 map，批量转换时开销很大。
func TestDictForCached(t *testing.T) {
	d := loadZH()
	for _, locale := range []string{"zh-hans", "zh-hant", "zh-cn", "zh-sg", "zh-my", "zh-tw", "zh-hk", "zh-mo"} {
		a := d.dictFor(locale)
		b := d.dictFor(locale)
		if reflect.ValueOf(a).Pointer() != reflect.ValueOf(b).Pointer() {
			t.Fatalf("locale %s: dictFor 未缓存，两次返回了不同的 map", locale)
		}
	}
}

// TestDictForComposition 确认地区表叠加在基础表之上，且不会污染基础表。
func TestDictForComposition(t *testing.T) {
	d := loadZH()
	cn := d.dictFor("zh-cn")
	hans := d.dictFor("zh-hans")
	for k, v := range d.zh2CN {
		if cn[k] != v {
			t.Fatalf("zh-cn 缺少地区映射 %q => %q", k, v)
		}
	}
	// 地区表允许覆盖同名词条（原有行为），所以只校验词条存在，不校验值相同。
	for k := range hans {
		if _, ok := cn[k]; !ok {
			t.Fatalf("zh-cn 缺少基础词条 %q", k)
		}
	}
	if len(hans) != len(d.zh2Hans) {
		t.Fatal("基础表被地区合成污染")
	}
}

// TestZhConvertConcurrent 并发转换下结果必须稳定，且不因共享只读 map 出错。
func TestZhConvertConcurrent(t *testing.T) {
	input := "繁體中文臺灣作業系統"
	want := zhConvert(input, "zh-cn")
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := zhConvert(input, "zh-cn"); got != want {
				t.Errorf("并发转换结果不一致: got %q want %q", got, want)
			}
		}()
	}
	wg.Wait()
}
