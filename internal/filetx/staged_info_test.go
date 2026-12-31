package filetx

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStagedInfoCapturesIdentityBeforeCloseAndRejectsAfterClose(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "target.txt")
	st, err := NewStage(dst, Options{})
	if err != nil {
		t.Fatalf("NewStage: %v", err)
	}
	defer st.Abort()
	if got := filepath.Base(st.Name()); got == "" || got == filepath.Base(dst) {
		t.Fatalf("临时文件名异常：%q", got)
	}
	if _, err := st.Write([]byte("abc")); err != nil {
		t.Fatal(err)
	}
	info, err := st.Info()
	if err != nil {
		t.Fatalf("关闭前应能从打开句柄取身份：%v", err)
	}
	if info.Size() != 3 {
		t.Fatalf("身份大小异常：%d", info.Size())
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Info(); err == nil {
		t.Fatal("关闭后 Info 应失败，避免误用失效句柄")
	}
	published, err := os.Stat(st.Name())
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(info, published) {
		t.Fatal("句柄身份应与发布前临时文件一致")
	}
}
