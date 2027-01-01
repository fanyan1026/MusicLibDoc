package filetx

import "errors"

// 覆盖发布原语：平台差异集中在这里，调用方只传入已经准备好的新文件 src、
// 目标 dst 和旧文件备份 backup。Linux 用 RENAME_EXCHANGE、macOS 用 RENAME_SWAP
// 原子交换避免并发覆盖；Windows 与其它 Unix 用 no-replace 发布，目标存在即失败。

// ErrExchangeUndoFailed 表示并发目标交换后无法原子换回：目标位置已是新文件、
// 被挤出的文件仍在 src，调用方必须保留两处路径交人工确认，不能删除 src。
var ErrExchangeUndoFailed = errors.New("覆盖发布交换未能回退")
