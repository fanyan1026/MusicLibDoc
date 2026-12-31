package intake

import "github.com/fanyan1026/MusicLibDoc/internal/store"

// TouchDst 在应用内改写库内目标文件（标签/封面/内嵌歌词）成功后刷新入库
// 账本的目标指纹；账本不可用或未命中记录不影响已经成功的写盘，只记告警。
func TouchDst(path string) {
	if path == "" {
		return
	}
	led, err := Default()
	if err != nil {
		return
	}
	if _, err := led.TouchDstFile(path); err != nil {
		store.Logf("WARN", "Failed to refresh intake ledger fingerprint after writing tags: "+err.Error())
	}
}
