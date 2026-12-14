package main

// 第二十份审计（major 1）：批量刮削标签/封面漏传 dry_run，勾着「仅预检不写入」
// 仍会真写标签并嵌入封面。源码已改成 withDryRun 包住请求体，这里在产物层再守一道：
// 运行时产物里每个 tag_fix: true 的请求体前面都必须出现 withDryRun(。
//
// 前端已切到原生 ES module（web/native/ 每段一个文件），拼接的 app.js 不再进二进制，
// 所以这条检查扫的是真正会被加载的 native 模块。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScrapeTagBodiesUseWithDryRun(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("web", "native", "*.js"))
	if err != nil || len(files) == 0 {
		t.Fatalf("读取 web/native/*.js 失败：%v（先运行 python tools/build_web.py）", err)
	}
	const anchor = "tag_fix: true"
	found := 0
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("读取 %s 失败：%v", f, err)
		}
		src := string(data)
		idx := 0
		for {
			i := strings.Index(src[idx:], anchor)
			if i < 0 {
				break
			}
			pos := idx + i
			found++
			start := pos - 700
			if start < 0 {
				start = 0
			}
			if !strings.Contains(src[start:pos], "withDryRun(") {
				t.Fatalf("%s：tag_fix: true 的请求体没有走 withDryRun，预检模式下会真写盘（偏移 %d）", filepath.Base(f), pos)
			}
			idx = pos + len(anchor)
		}
	}
	if found == 0 {
		t.Fatal("native 产物里没有找到 tag_fix: true，测试锚点已失效，请同步更新")
	}
}

// 拼接形态（app.js / classic.html）已从发布口径退场，只能在本地用
// `python tools/build_web.py --classic` 临时生成。这里守住二进制里不再出现它们：
// 一旦有人把 go:embed 的匹配式改回 web/*，这条会立刻红。
func TestEmbedHasOnlyNativeForm(t *testing.T) {
	for _, bad := range []string{"web/app.js", "web/classic.html"} {
		if _, err := webFS.ReadFile(bad); err == nil {
			t.Fatalf("%s 又被嵌进二进制了：拼接形态已退场，只保留 web/native/", bad)
		}
	}
	for _, want := range []string{
		"web/index.html", "web/login.html", "web/i18n.js",
		"web/style.css", "web/ui-icon.png", "web/native/app.mjs",
	} {
		if _, err := webFS.ReadFile(want); err != nil {
			t.Fatalf("%s 没有嵌进二进制：%v", want, err)
		}
	}
}
