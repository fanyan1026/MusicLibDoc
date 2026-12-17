package scan

// 曲库视图：歌手 → 专辑 → 曲目。字段名与前端 app.js 完全对齐。

import (
	"os"
	"strconv"
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
)

// readAudioTitleForView 供曲库视图按需读取文件真实 TITLE 标签；可替换便于测试。
// titleViewCache 缓存「按需读音频真实 TITLE」的结果（命中与空结果都缓存），
// 键是 path + mtime。老库里 title 被写成歌手名时，每次重建视图都会命中这段
// 纠错逻辑；以前每命中一首就整文件读一次音频，几千首能把首屏从毫秒拖到几十秒。
var titleViewCache sync.Map

var readAudioTitleForView = func(path string) string {
	if path == "" {
		return ""
	}
	key := path
	if st, err := os.Stat(path); err == nil {
		key = path + "\x00" + strconv.FormatInt(st.ModTime().UnixNano(), 10)
	} else {
		return ""
	}
	if v, ok := titleViewCache.Load(key); ok {
		return v.(string)
	}
	title := ""
	if info, err := media.ReadAudio(path); err == nil && info != nil {
		title = core.Str(info.Title)
	}
	titleViewCache.Store(key, title)
	return title
}

type albumLoc struct {
	dir    string
	single bool
}

var (
	albumLocMu  sync.Mutex
	albumLocIdx map[string]albumLoc
	albumLocVer uint64
)
