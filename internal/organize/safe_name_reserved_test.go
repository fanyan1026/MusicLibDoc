package organize

// Windows 保留名建不出目录/文件，曲目会永远入不了库：加下划线前缀而不是直接失败。
import (
	"strings"
	"testing"
)

// 去掉尾部点号可能露出空格，截断也可能停在空格/点号上；这些尾随字符会被
// Windows/SMB 静默裁掉，导致规划路径与实际落盘不一致。
func TestSafeNameTrimsTrailingSpaceAndDots(t *testing.T) {
	if got := SafeName("abc ."); got != "abc" {
		t.Fatalf("SafeName(%q)=%q，期望 abc", "abc .", got)
	}
	long := strings.Repeat("a", 179) + " .x"
	if got := SafeName(long); strings.HasSuffix(got, " ") || strings.HasSuffix(got, ".") {
		t.Fatalf("截断后仍带尾随空格/点号：%q", got)
	}
}

func TestSafeNameEscapesWindowsReservedNames(t *testing.T) {
	cases := map[string]string{"CON": "_CON", "con": "_con", "NUL.txt": "_NUL.txt", "LPT1": "_LPT1", "COM9": "_COM9"}
	for in, want := range cases {
		if got := SafeName(in); got != want {
			t.Fatalf("SafeName(%q)=%q，期望 %q", in, got, want)
		}
	}
	// 只是名字里含 CON 的正常名字不能被改；CLOCK 也不是现代 Windows 保留设备名。
	for _, name := range []string{"CONCERT", "Clock", "CLOCK$"} {
		if got := SafeName(name); got != name {
			t.Fatalf("%s 不应被改写，实际 %q", name, got)
		}
	}
}
