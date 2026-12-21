package scan

// 旧签名迁移与 mtime 精度比较。单独成文件，避免扫描主文件越过结构门禁。

import (
	"encoding/json"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// legacySecMtimeMax 是「秒级 mtime」的上界（约公元 33658 年）。
// 当前纳秒时间戳约为 1.7e18，远大于它，两者不会混淆。
const legacySecMtimeMax = int64(1e12)

// sigMtimeInt 把签名里的数字转成 int64。旧库经 JSON 读回时是 float64，
// 断点/内存里可能是 int64 或 json.Number。
func sigMtimeInt(v interface{}) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case int:
		return int64(x), true
	case float64:
		if x != x || x > float64(1<<62) || x < -float64(1<<62) {
			return 0, false
		}
		return int64(x), true
	case json.Number:
		n, err := x.Int64()
		return n, err == nil
	}
	return 0, false
}

// sigMtimeMatches 比较签名里的旧 mtime 与当前纳秒 mtime。
// 秒级旧值只比到秒；纳秒值对来自 JSON 的 float64 按同一浮点精度比较，
// 避免 1.7e18 被舍入后误判为文件已变。
func sigMtimeMatches(previous interface{}, currentNano int64) bool {
	if currentNano <= 0 {
		return false
	}
	old, ok := sigMtimeInt(previous)
	if !ok || old <= 0 {
		return false
	}
	if old < legacySecMtimeMax {
		return old == currentNano/int64(time.Second)
	}
	if _, fromJSON := previous.(float64); fromJSON {
		return old == int64(float64(currentNano))
	}
	return old == currentNano
}

// legacySigMatches 识别 2.3.21 之前的秒级曲目签名。
// 2.3.21 把 AudioSig/LrcSigArr 的 mtime 从 Unix() 改成 UnixNano()，旧库里的
// 签名因此永远对不上新签名，第一次增量会退化成逐首重读标签和歌词，还被
// balanced/gentle 档按曲目数限速，看起来比不限速的强制全量还慢。
// 这里只在「路径、规则版本、bi、文件大小、秒级 mtime、歌词 MD5」全部一致时
// 承认旧签名，并把它升级成新格式；同一秒内、大小相同的重写在迁移这一轮
// 仍可能漏掉，迁移完成后下一轮恢复纳秒精度。
func legacySigMatches(oldSig, sig interface{}) bool {
	oldArr, ok := oldSig.([]interface{})
	if !ok || len(oldArr) != 4 {
		return false
	}
	newArr, ok := sig.([]interface{})
	if !ok || len(newArr) != 4 {
		return false
	}
	if core.Str(oldArr[2]) != core.Str(newArr[2]) || core.Str(oldArr[3]) != core.Str(newArr[3]) {
		return false
	}
	return legacyAudioSigMatches(oldArr[0], newArr[0]) && legacyLrcSigMatches(oldArr[1], newArr[1])
}

func legacyAudioSigMatches(oldRaw, newRaw interface{}) bool {
	oldAudio, ok := oldRaw.([]interface{})
	if !ok || len(oldAudio) < 2 {
		return false
	}
	newAudio, ok := newRaw.([]interface{})
	if !ok || len(newAudio) < 2 {
		return false
	}
	oldSize, ok := sigMtimeInt(oldAudio[0])
	if !ok {
		return false
	}
	newSize, ok := sigMtimeInt(newAudio[0])
	if !ok || oldSize != newSize {
		return false
	}
	oldMT, ok := sigMtimeInt(oldAudio[1])
	if !ok || oldMT <= 0 || oldMT >= legacySecMtimeMax {
		return false
	}
	newMT, ok := sigMtimeInt(newAudio[1])
	return ok && newMT > 0 && oldMT == newMT/int64(time.Second)
}

func legacyLrcSigMatches(oldRaw, newRaw interface{}) bool {
	oldLrc, ok := oldRaw.([]interface{})
	if !ok || len(oldLrc) < 3 {
		return false
	}
	newLrc, ok := newRaw.([]interface{})
	if !ok || len(newLrc) < 3 {
		return false
	}
	oldSize, ok := sigMtimeInt(oldLrc[0])
	if !ok {
		return false
	}
	newSize, ok := sigMtimeInt(newLrc[0])
	if !ok || oldSize != newSize || core.Str(oldLrc[2]) != core.Str(newLrc[2]) {
		return false
	}
	oldMT, ok := sigMtimeInt(oldLrc[1])
	if !ok {
		return false
	}
	newMT, ok := sigMtimeInt(newLrc[1])
	if !ok {
		return false
	}
	if oldMT == 0 && newMT == 0 {
		return true
	}
	if oldMT <= 0 || newMT <= 0 {
		return false
	}
	if oldMT < legacySecMtimeMax {
		return oldMT == newMT/int64(time.Second)
	}
	return sigMtimeMatches(oldLrc[1], newMT)
}
