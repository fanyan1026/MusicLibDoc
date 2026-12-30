package jobs

import (
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/tracksig"
)

// MigrateAutoBaselines 把 auto_sig/auto_try_sig 迁移为 newSig 的规范键。
// 只有旧基线确实对应当前文件时才改写：oldSig 与 newSig 等价（SameSig 或旧秒级
// 签名 migration），或者旧基线本来就是 newSig 的旧文本渲染。文件真的变更时
// 不能把旧基线改写成新签名，否则新版本会被当成已处理跳过。返回是否改写。
// migrateAutoBaselines 把 auto_sig/auto_try_sig 迁移为 newSig 的规范键。
// 所有权归 jobs 自动刮削/合并，纯签名比较与旧格式兼容由 tracksig 提供。
func migrateAutoBaselines(rec *model.Track, oldSig, newSig interface{}) bool {
	if rec == nil {
		return false
	}
	newKey := tracksig.SigKey(newSig)
	if newKey == "" {
		return false
	}
	equivalent := tracksig.SameSig(oldSig, newSig) || tracksig.LegacySigMatches(oldSig, newSig)
	legacyNew, hasLegacy := tracksig.LegacySecondsSig(newSig)
	changed := false
	for _, field := range []*string{&rec.AutoSig, &rec.AutoTrySig} {
		stored := *field
		if stored == "" || stored == newKey {
			continue
		}
		match := tracksig.SigMatchesStored(stored, newSig)
		if !match && equivalent && oldSig != nil {
			match = tracksig.SigMatchesStored(stored, oldSig)
		}
		if !match && equivalent && hasLegacy {
			match = tracksig.SigMatchesStored(stored, legacyNew)
		}
		if match {
			*field = newKey
			changed = true
		}
	}
	return changed
}
