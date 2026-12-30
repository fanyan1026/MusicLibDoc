// Package tracksig 提供曲目签名归一、旧秒级签名兼容与旧基线文本匹配的纯函数。
package tracksig

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// LegacySecMtimeMax 是「秒级 mtime」的上界（约公元 33658 年）。
// 当前纳秒时间戳约为 1.7e18，远大于它，两者不会混淆。
const LegacySecMtimeMax = int64(1e12)

// SigMtimeInt 把签名里的数字转成 int64。旧库经 JSON 读回时是 float64，
// 断点/内存里可能是 int64 或 json.Number。
func SigMtimeInt(v interface{}) (int64, bool) {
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

// SigMtimeMatches 比较签名里的旧 mtime 与当前纳秒 mtime。
// 秒级旧值只比到秒；纳秒值对来自 JSON 的 float64 按同一浮点精度比较，
// 避免 1.7e18 被舍入后误判为文件已变。
func SigMtimeMatches(previous interface{}, currentNano int64) bool {
	if currentNano <= 0 {
		return false
	}
	old, ok := SigMtimeInt(previous)
	if !ok || old <= 0 {
		return false
	}
	if old < LegacySecMtimeMax {
		return old == currentNano/int64(time.Second)
	}
	if _, fromJSON := previous.(float64); fromJSON {
		return old == int64(float64(currentNano))
	}
	return old == currentNano
}

// LegacySigMatches 识别 2.3.21 之前的秒级曲目签名。
// 2.3.21 把 AudioSig/LrcSigArr 的 mtime 从 Unix() 改成 UnixNano()，旧库里的
// 签名因此永远对不上新签名，第一次增量会退化成逐首重读标签和歌词，还被
// balanced/gentle 档按曲目数限速，看起来比不限速的强制全量还慢。
// 这里只在「路径、规则版本、bi、文件大小、秒级 mtime、歌词 MD5」全部一致时
// 承认旧签名，并把它升级成新格式；同一秒内、大小相同的重写在迁移这一轮
// 仍可能漏掉，迁移完成后下一轮恢复纳秒精度。
func LegacySigMatches(oldSig, sig interface{}) bool {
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
	oldSize, ok := SigMtimeInt(oldAudio[0])
	if !ok {
		return false
	}
	newSize, ok := SigMtimeInt(newAudio[0])
	if !ok || oldSize != newSize {
		return false
	}
	oldMT, ok := SigMtimeInt(oldAudio[1])
	if !ok || oldMT <= 0 || oldMT >= LegacySecMtimeMax {
		return false
	}
	newMT, ok := SigMtimeInt(newAudio[1])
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
	oldSize, ok := SigMtimeInt(oldLrc[0])
	if !ok {
		return false
	}
	newSize, ok := SigMtimeInt(newLrc[0])
	if !ok || oldSize != newSize || core.Str(oldLrc[2]) != core.Str(newLrc[2]) {
		return false
	}
	oldMT, ok := SigMtimeInt(oldLrc[1])
	if !ok {
		return false
	}
	newMT, ok := SigMtimeInt(newLrc[1])
	if !ok {
		return false
	}
	if oldMT == 0 && newMT == 0 {
		return true
	}
	if oldMT <= 0 || newMT <= 0 {
		return false
	}
	if oldMT < LegacySecMtimeMax {
		return oldMT == newMT/int64(time.Second)
	}
	return SigMtimeMatches(oldLrc[1], newMT)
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

func legacySigTextMatches(stored string, sig interface{}) bool {
	want, ok := normalizeSigNumbers(sig).([]interface{})
	if !ok {
		return false
	}
	pos := 0
	return matchSigText(stored, &pos, want) && pos == len(stored)
}

// matchSigText 按期望结构匹配旧版 fmt.Sprint 文本。fmt 对字符串不加引号，
// 空字符串元素会表现为连续空格（如 [0 0 ]），不能先按空格分词再比结构；
// 这里按期望数组的元素个数逐个消费，空串消费零个字符，保留元素位置。
func matchSigText(s string, pos *int, want interface{}) bool {
	switch w := want.(type) {
	case []interface{}:
		if !matchSigByte(s, pos, '[') {
			return false
		}
		for i, elem := range w {
			if i > 0 && !matchSigByte(s, pos, ' ') {
				return false
			}
			if !matchSigText(s, pos, elem) {
				return false
			}
		}
		return matchSigByte(s, pos, ']')
	case string:
		if !strings.HasPrefix(s[*pos:], w) {
			return false
		}
		*pos += len(w)
		return true
	case float64:
		start := *pos
		for *pos < len(s) && s[*pos] != ' ' && s[*pos] != '[' && s[*pos] != ']' {
			*pos++
		}
		if start == *pos {
			return false
		}
		got, err := strconv.ParseFloat(s[start:*pos], 64)
		return err == nil && got == w
	default:
		raw := "<nil>"
		if want != nil {
			raw = core.Str(want)
		}
		if !strings.HasPrefix(s[*pos:], raw) {
			return false
		}
		*pos += len(raw)
		return true
	}
}

func matchSigByte(s string, pos *int, b byte) bool {
	if *pos >= len(s) || s[*pos] != b {
		return false
	}
	*pos++
	return true
}

// LegacySecondsSig 从当前纳秒签名反推出等价的旧秒级签名，用于识别
// 已经升级到新 sig 的库里残留的旧 auto_sig/auto_try_sig 文本。
func LegacySecondsSig(sig interface{}) (interface{}, bool) {
	arr, ok := sig.([]interface{})
	if !ok || len(arr) < 2 {
		return nil, false
	}
	audio, ok := LegacyMtimePart(arr[0])
	if !ok {
		return nil, false
	}
	lrc, ok := LegacyMtimePart(arr[1])
	if !ok {
		return nil, false
	}
	out := append([]interface{}{}, arr...)
	out[0], out[1] = audio, lrc
	return out, true
}

func LegacyMtimePart(v interface{}) (interface{}, bool) {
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
			conv, ok := LegacyMtimePart(child)
			if !ok {
				return nil, false
			}
			out[i] = conv
		}
		return out, true
	}
	mt, ok := SigMtimeInt(arr[1])
	if !ok {
		return nil, false
	}
	out := append([]interface{}{}, arr...)
	if mt >= LegacySecMtimeMax {
		out[1] = mt / int64(time.Second)
	}
	return out, true
}

// RulesVer 是扫描判定规则版本，进入曲目签名。
const RulesVer = "1.8.38"

func SameSig(a, b interface{}) bool {
	ja, _ := json.Marshal(normalizeSigNumbers(a))
	jb, _ := json.Marshal(normalizeSigNumbers(b))
	return string(ja) == string(jb)
}

// SigKey 返回可持久化的稳定签名键：数组签名先做 JSON 数值归一，再编码成 JSON，
// 内存里的 int64 与 SQLite 读回的 float64 得到同一串；非数组签名（测试或旧数据
// 里的纯字符串）保持 core.Str 原文，避免改变已有字符串签名的比较口径。
func SigKey(v interface{}) string {
	if _, ok := v.([]interface{}); !ok {
		return core.Str(v)
	}
	raw, err := json.Marshal(normalizeSigNumbers(v))
	if err != nil {
		return core.Str(v)
	}
	return string(raw)
}

// SigText 返回旧版 core.Str 在数值归一后生成的签名文本，仅用于兼容升级前
// 已经写进 auto_sig/auto_try_sig 的旧格式基线。
func SigText(v interface{}) string {
	return core.Str(normalizeSigNumbers(v))
}

// normalizeSigNumbers 把签名经过一次 JSON 往返归一：内存里的 AudioSig 用 int64，
// 从库里/断点里读回来的数字是 float64，直接 Marshal 会因 1e+18 与整数写法不同而误判变更。
func normalizeSigNumbers(v interface{}) interface{} {
	raw, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return v
	}
	return out
}
