package provider

import (
	"context"
)

// 本文件只在测试编译时存在（文件名以 _test.go 结尾），生产构建完全不含。
// 这里的东西是本包测试要碰的私有实现，生产路径不需要导出。

// MusicBrainzArtistCtx 查一个艺人的国家与地区（兼容旧调用）。
func MusicBrainzArtistCtx(ctx context.Context, cfg *Runtime, name string) (string, string, error) {
	info, err := MusicBrainzArtistInfoCtx(ctx, cfg, name)
	return info.Country, info.Area, err
}

func QqLyric(cfg *Runtime, songmid string) string {
	text, _ := QqLyricEx(cfg, songmid)
	return text
}
