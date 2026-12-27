package scan

// 旧签名迁移与 mtime 精度比较。单独成文件，避免扫描主文件越过结构门禁。

import (
	"encoding/json"
	"strconv"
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

// SigMatchesStored 判断 auto_sig/auto_try_sig 已存的文本是否对应当前 sig。
// 新版保存规范 JSON 键（SigKey）；旧版保存 fmt.Sprint 文本，内存 int64 与数据库
// float64 的数字渲染不同（整数 / 科学计数法 / .0 后缀），这里按数值统一比较，
// 避免升级重启后旧基线整库失配。
func SigMatchesStored(stored string, sig interface{}) bool {
	if stored == "" {
		return false
	}
	if stored == SigKey(sig) || stored == SigText(sig) || stored == core.Str(sig) {
		return true
	}
	// 非数组签名没有数值渲染差异，精确比较即可。
	if _, ok := sig.([]interface{}); !ok {
		return false
	}
	return legacySigTextMatches(stored, sig)
}

type sigTextNode struct {
	isArr bool
	arr   []sigTextNode
	raw   string
}

func legacySigTextMatches(stored string, sig interface{}) bool {
	node, ok := parseSigText(stored)
	if !ok {
		return false
	}
	want, ok := normalizeSigNumbers(sig).([]interface{})
	if !ok {
		return false
	}
	return sigNodeMatches(node, want)
}

func parseSigText(s string) (sigTextNode, bool) {
	pos := 0
	node, ok := parseSigTextNode(s, &pos)
	if !ok {
		return sigTextNode{}, false
	}
	for pos < len(s) && s[pos] == ' ' {
		pos++
	}
	if pos != len(s) {
		return sigTextNode{}, false
	}
	return node, true
}

func parseSigTextNode(s string, pos *int) (sigTextNode, bool) {
	for *pos < len(s) && s[*pos] == ' ' {
		*pos = *pos + 1
	}
	if *pos >= len(s) {
		return sigTextNode{}, false
	}
	if s[*pos] == '[' {
		*pos = *pos + 1
		node := sigTextNode{isArr: true}
		for {
			for *pos < len(s) && s[*pos] == ' ' {
				*pos = *pos + 1
			}
			if *pos < len(s) && s[*pos] == ']' {
				*pos = *pos + 1
				return node, true
			}
			child, ok := parseSigTextNode(s, pos)
			if !ok {
				return sigTextNode{}, false
			}
			node.arr = append(node.arr, child)
			if *pos >= len(s) {
				return sigTextNode{}, false
			}
			if s[*pos] == ']' {
				*pos = *pos + 1
				return node, true
			}
			if s[*pos] != ' ' {
				return sigTextNode{}, false
			}
		}
	}
	start := *pos
	for *pos < len(s) && s[*pos] != ' ' && s[*pos] != '[' && s[*pos] != ']' {
		*pos = *pos + 1
	}
	if start == *pos {
		return sigTextNode{}, false
	}
	return sigTextNode{raw: s[start:*pos]}, true
}

func sigNodeMatches(node sigTextNode, want interface{}) bool {
	if arr, ok := want.([]interface{}); ok {
		if !node.isArr || len(node.arr) != len(arr) {
			return false
		}
		for i := range arr {
			if !sigNodeMatches(node.arr[i], arr[i]) {
				return false
			}
		}
		return true
	}
	if node.isArr {
		return false
	}
	if f, ok := want.(float64); ok {
		got, err := strconv.ParseFloat(node.raw, 64)
		return err == nil && got == f
	}
	return node.raw == core.Str(want)
}

// legacySecondsSig 从当前纳秒签名反推出等价的旧秒级签名，用于识别
// 已经升级到新 sig 的库里残留的旧 auto_sig/auto_try_sig 文本。
func legacySecondsSig(sig interface{}) (interface{}, bool) {
	arr, ok := sig.([]interface{})
	if !ok || len(arr) < 2 {
		return nil, false
	}
	audio, ok := legacyMtimePart(arr[0])
	if !ok {
		return nil, false
	}
	lrc, ok := legacyMtimePart(arr[1])
	if !ok {
		return nil, false
	}
	out := append([]interface{}{}, arr...)
	out[0], out[1] = audio, lrc
	return out, true
}

func legacyMtimePart(v interface{}) (interface{}, bool) {
	arr, ok := v.([]interface{})
	if !ok || len(arr) < 2 {
		return nil, false
	}
	if _, nested := arr[0].([]interface{}); nested {
		out := make([]interface{}, len(arr))
		for i := range arr {
			child, ok := arr[i].([]interface{})
			if !ok {
				out[i] = arr[i]
				continue
			}
			conv, ok := legacyMtimePart(child)
			if !ok {
				return nil, false
			}
			out[i] = conv
		}
		return out, true
	}
	mt, ok := sigMtimeInt(arr[1])
	if !ok {
		return nil, false
	}
	out := append([]interface{}{}, arr...)
	if mt >= legacySecMtimeMax {
		out[1] = mt / int64(time.Second)
	}
	return out, true
}

// MigrateAutoBaselines 把 auto_sig/auto_try_sig 迁移为 newSig 的规范键。
// 只有旧基线确实对应当前文件时才改写：oldSig 与 newSig 等价（SameSig 或旧秒级
// 签名 migration），或者旧基线本来就是 newSig 的旧文本渲染。文件真的变更时
// 不能把旧基线改写成新签名，否则新版本会被当成已处理跳过。返回是否改写。
func MigrateAutoBaselines(rec Obj, oldSig, newSig interface{}) bool {
	if rec == nil {
		return false
	}
	newKey := SigKey(newSig)
	if newKey == "" {
		return false
	}
	equivalent := SameSig(oldSig, newSig) || legacySigMatches(oldSig, newSig)
	legacyNew, hasLegacy := legacySecondsSig(newSig)
	changed := false
	for _, k := range []string{"auto_sig", "auto_try_sig"} {
		stored := core.Str(rec[k])
		if stored == "" || stored == newKey {
			continue
		}
		match := SigMatchesStored(stored, newSig)
		if !match && equivalent && oldSig != nil {
			match = SigMatchesStored(stored, oldSig)
		}
		if !match && equivalent && hasLegacy {
			match = SigMatchesStored(stored, legacyNew)
		}
		if match {
			rec[k] = newKey
			changed = true
		}
	}
	return changed
}
