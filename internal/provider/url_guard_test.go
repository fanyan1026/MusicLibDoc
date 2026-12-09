package provider

import "testing"

func TestCheckExternalURLBlocksInternalTargets(t *testing.T) {
	bad := []string{
		"http://127.0.0.1/admin",
		"http://localhost:8080/",
		"http://192.168.0.50/api",
		"http://10.0.0.1:2375/containers/json",
		"http://[::1]/",
		"http://169.254.169.254/latest/meta-data/",
		"file:///etc/passwd",
		"gopher://127.0.0.1:11211/_stats",
		"http://user:pass@example.com/",
		"//example.com/a",
	}
	for _, u := range bad {
		if err := CheckExternalURL(u); err == nil {
			t.Fatalf("%s 应被拒绝", u)
		}
	}
}

func TestNormalizeImgURL(t *testing.T) {
	cases := map[string]string{
		"//y.gtimg.cn/music/photo.jpg":   "https://y.gtimg.cn/music/photo.jpg",
		"http://p1.music.126.net/a.jpg":  "https://p1.music.126.net/a.jpg",
		"https://p1.music.126.net/a.jpg": "https://p1.music.126.net/a.jpg",
	}
	for in, want := range cases {
		if got := normalizeImgURL(in); got != want {
			t.Fatalf("normalizeImgURL(%q)=%q，应为 %q", in, got, want)
		}
	}
}
