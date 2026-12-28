package media

import "testing"

func TestCodecRegistryCoversTagioReadCaps(t *testing.T) {
	exts := []string{
		".flac", ".mp3", ".m4a", ".m4b", ".mp4", ".wav", ".ape", ".dsf", ".dff",
		".ogg", ".opus", ".oga", ".wma", ".asf",
	}
	for _, ext := range exts {
		if !codecCoversCaps(ext) {
			t.Fatalf("格式 %s 在 tagio 中可读，但 media codec 未登记读取器", ext)
		}
	}
}

func TestCodecForExtUnknown(t *testing.T) {
	if _, ok := codecForExt(".unknown"); ok {
		t.Fatal("未知扩展名不应命中 codec 注册表")
	}
}
