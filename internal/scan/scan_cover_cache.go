package scan

import (
	"os"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/coverlib"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
)

// 封面查找缓存实现已迁至 internal/coverlib；这里保留扫描流程与测试使用的薄包装。

// readAudioForCover 供测试模拟读音频失败/恢复；生产环境就是 media.ReadAudio。
var readAudioForCover = media.ReadAudio

var (
	coverNoEmbedded sync.Map
	coverReadFailed sync.Map
)

const coverReadFailedTTL = 60 * time.Second

func CoverCached(dir string, top bool) (string, bool) { return coverlib.CoverCached(dir, top) }

func CoverStore(dir, path string, top bool) { coverlib.CoverStore(dir, path, top) }

func CoverClear() {
	coverlib.CoverClear()
	coverNoEmbedded.Range(func(k, _ interface{}) bool {
		coverNoEmbedded.Delete(k)
		return true
	})
	coverReadFailed.Range(func(k, _ interface{}) bool {
		coverReadFailed.Delete(k)
		return true
	})
	CoverExistsClear()
}

func prefillCoverCache(dir string, entries []os.DirEntry, dirMod int64) {
	coverlib.PrefillCache(dir, entries, dirMod)
}

func FindCover(albumDir string, top bool) string { return coverlib.FindCover(albumDir, top) }
