package fix

import (
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// touchIntakeDst 在应用内改写库内音频（写标签/内嵌歌词）成功后刷新入库账本的
// 目标指纹与内容哈希，避免账本停在旧大小/mtime 导致撤销被误判为换歌。
// 账本不可用或未命中记录不影响修复动作本身，只记录告警。
func touchIntakeDst(path string) {
	if path == "" {
		return
	}
	led, err := intake.Default()
	if err != nil {
		return
	}
	if _, err := led.TouchDstFile(path); err != nil {
		store.Logf("WARN", "Failed to refresh intake ledger fingerprint after writing tags: "+err.Error())
	}
}
