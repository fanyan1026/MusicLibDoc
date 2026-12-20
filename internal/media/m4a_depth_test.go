package media

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func m4aBox(typ string, body []byte) []byte {
	out := make([]byte, 8, 8+len(body))
	binary.BigEndian.PutUint32(out, uint32(8+len(body)))
	copy(out[4:8], typ)
	return append(out, body...)
}

// 深嵌套的 udta 盒子不能把解析器递归爆栈：栈溢出是 fatal，recover 不住。
func TestReadM4ADeepNestingDoesNotOverflow(t *testing.T) {
	body := m4aBox("udta", nil)
	for i := 0; i < 5000; i++ {
		body = m4aBox("udta", body)
	}
	moov := m4aBox("moov", body)
	var f []byte
	f = append(f, m4aBox("ftyp", []byte("M4A \x00\x00\x00\x00"))...)
	f = append(f, moov...)

	path := filepath.Join(t.TempDir(), "deep.m4a")
	if err := os.WriteFile(path, f, 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := ReadM4A(path)
	if err != nil {
		t.Fatalf("深嵌套文件不应报错：%v", err)
	}
	if info == nil {
		t.Fatal("没有返回信息")
	}
}
