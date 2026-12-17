package media

// staging 模板里的扩展名：自带 "*" 时 CreateTemp 会把随机串塞进扩展名，
// 文件头识别失败、标签永远写不进去。
import "testing"

func TestStageExtDropsWildcardExtensions(t *testing.T) {
	cases := map[string]string{".flac": ".flac", ".Mp3": ".Mp3", ".m4a": ".m4a",
		".mp*3": "", ".*": "", ".verylongextension": "", "": ""}
	for in, want := range cases {
		if got := stageExt(in); got != want {
			t.Fatalf("stageExt(%q)=%q，期望 %q", in, got, want)
		}
	}
}
