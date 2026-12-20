package media

import ()

// 本文件只在测试编译时存在（文件名以 _test.go 结尾），生产构建完全不含。
// 这里的东西是本包测试要碰的私有实现，生产路径不需要导出。

// ThumbnailJPEG 把内嵌封面缩到 240px 宽，返回可直接落盘的小 JPEG。
// 扫描阶段遇到大于 200KB 的内嵌封面时不再把整张原图塞进扫描期的封面暂存表：
// 上千首曲目的内嵌图会把内存撑爆，而界面本来就只用缩略图。
func ThumbnailJPEG(data []byte) []byte {
	return ThumbnailJPEGWidth(data, CoverThumbWidth)
}

// EstimateMP3Duration 估算整首时长。
//
// 旧实现拿「读到的前 8 KiB」当整首音频长度算：128 kbps 的文件会算出约 0.5 秒，
// 于是歌词时间轴清理把 duration+5 秒之后的整段歌词当成多余行删掉。
// 现在用文件里的真实音频字节数，并优先读首帧的 Xing/Info 帧数（VBR 也准）。
func EstimateMP3Duration(head []byte, audioBytes int64) float64 {
	d, _ := estimateMP3Duration(head, audioBytes)
	return d
}

// ParseID3 解析 ID3v2 帧体；调用方没有传标签头 flags 时按无 unsync 处理。
func ParseID3(body []byte, ver byte, info *AudioInfo) {
	ParseID3WithHeader(body, ver, 0, info)
}
