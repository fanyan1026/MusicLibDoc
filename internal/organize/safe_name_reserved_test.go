package organize

// Windows 保留名建不出目录/文件，曲目会永远入不了库：加下划线前缀而不是直接失败。
import "testing"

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
