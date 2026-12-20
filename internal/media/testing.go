package media

// 本文件只放「跨包测试需要、但生产路径不调用」的入口。
//
// 为什么不放 export_test.go：cmd/musiclibdoc 的集成测试在别的包，_test.go 里的
// 符号对外不可见。这里的函数没有任何生产调用点，链接器会把它们丢掉，不进二进制。
// 同包测试专用的入口仍然放 export_test.go，不要往这里加。
// 生产代码真的需要的入口在定义处直接导出（例如 ID3 文本帧用 TextFrameVersion、
// 缩略图清理用 ThumbGCBefore），不要在这里做转发壳。

// TXXXFrame 写一帧带描述的 ID3v2.3 TXXX，供测试构造带自定义键的标签体。
func TXXXFrame(key, value string) []byte {
	return txxxFrameVersion(3, key, value)
}
