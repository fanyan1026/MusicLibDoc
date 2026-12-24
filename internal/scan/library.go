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
// 缓存有固定上限：文件频繁改动时旧 path+mtime 键不会无限堆积，满后整批清空重来。
const titleViewCacheMax = 4096

var titleViewCache = &titleViewMemo{items: map[string]string{}}

type titleViewMemo struct {
	mu    sync.Mutex
	items map[string]string
}

func (c *titleViewMemo) get(key string) (string, bool) {
	c.mu.Lock()
	v, ok := c.items[key]
	c.mu.Unlock()
	return v, ok
}

func (c *titleViewMemo) put(key, val string) {
	c.mu.Lock()
	if _, ok := c.items[key]; !ok && len(c.items) >= titleViewCacheMax {
		clear(c.items)
	}
	c.items[key] = val
	c.mu.Unlock()
}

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
	if v, ok := titleViewCache.get(key); ok {
		return v
	}
	title := ""
	if info, err := media.ReadAudio(path); err == nil && info != nil {
		title = core.Str(info.Title)
	}
	titleViewCache.put(key, title)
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
