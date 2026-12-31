package match

import (
	"strconv"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 本文件只在测试编译时存在（文件名以 _test.go 结尾），生产构建完全不含。
// 这里的东西是本包测试要碰的私有实现，生产路径不需要导出。

// AlbumCalcCacheReset 手动清空专辑计算缓存（曲库被外部整体替换时用）。
func AlbumCalcCacheReset() {
	albumCalcMu.Lock()
	albumCalcMap = map[string]*albumCalc{}
	albumCalcFlys = map[string]*albumCalcFlight{}
	albumCalcGen = 0
	albumCalcMu.Unlock()
}

// SeedAlbumCalcFlightForTest 预置一条尚未从 in-flight 表移除的专辑计算 flight，
// 返回对应键。sameGen=true 时 done 已关闭且 gen 等于当前曲库版本（等待者复用结果）；
// sameGen=false 时 gen 落后（等待者醒来后必须丢弃旧结果并重算）。
// 调用方可据此确定性覆盖等待分支，不依赖并发调度先后。
func SeedAlbumCalcFlightForTest(albumID string, meta map[string]model.Album, c *albumCalc, sameGen bool) string {
	m := AlbumMetaFor(meta, albumID)
	key := albumID + "\x00" + m.ID + "\x00" + m.Source +
		"\x00" + strconv.Itoa(len(m.Songs)) + "\x00" + strconv.Itoa(len(m.SongsMeta))
	gen := store.DataVersion()
	if !sameGen {
		gen++
	}
	done := make(chan struct{})
	if sameGen {
		close(done)
	}
	albumCalcMu.Lock()
	albumCalcGen = store.DataVersion()
	albumCalcFlys[key] = &albumCalcFlight{done: done, c: c, gen: gen}
	albumCalcMu.Unlock()
	return key
}

// RemoveAlbumCalcFlightForTest 模拟 leader 收尾：从 in-flight 表移除并关闭 done。
func RemoveAlbumCalcFlightForTest(key string) {
	albumCalcMu.Lock()
	fly := albumCalcFlys[key]
	delete(albumCalcFlys, key)
	if fly != nil {
		close(fly.done)
	}
	albumCalcMu.Unlock()
}
