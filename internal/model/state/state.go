// Package state 定义曲目持久化聚合里的上下文状态值类型与物理字段分组。
// 只依赖纯算法与出现位包，不反向依赖 model/codec；model 通过类型别名与嵌入
// 保持现有字段访问和 JSON/SQLite 形状不变。
package state

import (
	"fmt"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model/presence"
)

// NoteParams 是可本地化备注/执行说明的结构化键值参数；键随备注码变化，
// 但 JSON 形态固定为对象，供整理回执、入库账本与 HTTP 备注参数共享。
type NoteParams map[string]any

// CloneValue 深拷贝曲库记录里的可变容器。记录中混着 Obj、[]interface{}、
// []Obj、[]string 等类型，写盘失败回滚、变更集落库都必须脱离调用方持有
// 的原始对象，不能只拷顶层 map。
func CloneValue(v interface{}) interface{} {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			out[k] = CloneValue(item)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, item := range x {
			out[i] = CloneValue(item)
		}
		return out
	case []map[string]any:
		out := make([]map[string]any, len(x))
		for i, item := range x {
			out[i] = CloneValue(item).(map[string]any)
		}
		return out
	case []string:
		out := make([]string, len(x))
		copy(out, x)
		return out
	case map[string]string:
		out := make(map[string]string, len(x))
		for k, item := range x {
			out[k] = item
		}
		return out
	default:
		return v
	}
}

// Issue 是曲目的一条检测/修复建议。
type Issue struct {
	Code   string         `json:"code"`
	Level  string         `json:"level,omitempty"`
	Detail string         `json:"detail,omitempty"`
	Fix    string         `json:"fix,omitempty"`
	Extra  map[string]any `json:"-"`
}

// NoteParams 把问题记录转成任务摘要/事件使用的参数对象；未知字段随 Extra 保留。
// 该投影属于领域值对象到任务摘要载荷的固定映射，不参与持久化 codec。
func (is Issue) NoteParams() NoteParams {
	o := NoteParams{}
	for k, v := range is.Extra {
		o[k] = v
	}
	if is.Code != "" {
		o["code"] = is.Code
	}
	if is.Level != "" {
		o["level"] = is.Level
	}
	if is.Detail != "" {
		o["detail"] = is.Detail
	}
	if is.Fix != "" {
		o["fix"] = is.Fix
	}
	return o
}

// Clone 深拷贝问题记录及其扩展字段，调用方修改副本不会污染曲库中的共享 issue。
func (is Issue) Clone() Issue {
	c := is
	if is.Extra != nil {
		c.Extra = CloneValue(is.Extra).(map[string]any)
	}
	return c
}

// LyricReviewParams 是低覆盖直取提示的结构化参数，JSON 键保持旧协议。
type LyricReviewParams struct {
	Coverage string `json:"coverage"`
	TailGap  string `json:"tail_gap"`
}

// typed-boundary: 未知扩展字段透传边界：Extra 仅保存未识别的历史/插件键
// Verify 是单首曲目联网核对结论的固定字段集合。
// 历史库或插件写入的未识别键保留在 Extra，转回 map 时原样输出。
// 持久化/JSON 编解码收口在 internal/model/codec。
type Verify struct {
	Status string
	Sim    float64
	Source string
	Detail string
	At     int64
	Rules  string
	Sig    string
	Extra  map[string]any

	// present 记录原始 map 中出现过的键（包括值为空串/0 的键），
	// 用于 TrackFromObj -> Obj 的往返保真；直接构造结构体时无需设置。
	present uint8
}

// NewVerify 按联网核对的完整写入字段构造结论（保持旧 map 的字段集）。
func NewVerify(status string, sim float64, source, detail string, at int64, rules, sig string) *Verify {
	v := &Verify{
		Status: status, Sim: sim, Source: source, Detail: detail,
		At: at, Rules: rules, Sig: sig,
	}
	v.SetPresenceBits(presence.VerifyStatus | presence.VerifySim | presence.VerifySource | presence.VerifyDetail |
		presence.VerifyAt | presence.VerifyRules | presence.VerifySig)
	return v
}

// Clone 深拷贝核对结论及 Extra，避免修改副本污染原记录。
func (v *Verify) Clone() *Verify {
	if v == nil {
		return nil
	}
	c := *v
	if v.Extra != nil {
		c.Extra = CloneValue(v.Extra).(map[string]any)
	}
	return &c
}

// PresenceBits 返回核对结论的出现位。
func (v *Verify) PresenceBits() uint8 { return v.present }

// SetPresenceBits 设置核对结论的出现位。
func (v *Verify) SetPresenceBits(bits uint8) { v.present = bits }

// typed-boundary: 未知扩展字段透传边界：Extra 仅保存未识别的历史/插件键
// Compare 是「已有歌词比对」存疑结论。
type Compare struct {
	Verdict string         `json:"verdict,omitempty"`
	Sig     any            `json:"sig,omitempty"`
	Cov     float64        `json:"cov,omitempty"`
	Source  string         `json:"source,omitempty"`
	At      int64          `json:"at,omitempty"`
	Detail  string         `json:"detail,omitempty"`
	Extra   map[string]any `json:"-"`
	present uint16
}

const (
	compareVerdict = presence.CompareVerdict
	compareSig     = presence.CompareSig
	compareCov     = presence.CompareCov
	compareSource  = presence.CompareSource
	compareAt      = presence.CompareAt
	compareDetail  = presence.CompareDetail
)

// Clone 深拷贝比对结论及未知扩展字段。
func (c *Compare) Clone() *Compare {
	if c == nil {
		return nil
	}
	cp := *c
	if c.Sig != nil {
		cp.Sig = CloneValue(c.Sig)
	}
	if c.Extra != nil {
		cp.Extra = CloneValue(c.Extra).(map[string]any)
	}
	return &cp
}

// PresenceBits 返回歌词比对结论的出现位。
func (c *Compare) PresenceBits() uint16 { return c.present }

// SetPresenceBits 设置歌词比对结论的出现位。
func (c *Compare) SetPresenceBits(bits uint16) { c.present = bits }

// typed-boundary: 未知扩展字段透传边界：Extra 仅保存未识别的历史/插件键
// Lossless 是落库的频谱判定结论（原 lossless 对象）。
type Lossless struct {
	Level      string         `json:"level,omitempty"`
	CutoffHz   float64        `json:"cutoff_hz,omitempty"`
	NyquistHz  float64        `json:"nyquist_hz,omitempty"`
	CliffDB    float64        `json:"cliff_db,omitempty"`
	HFDB       float64        `json:"hf_db,omitempty"`
	EffBits    int            `json:"eff_bits,omitempty"`
	Channel    string         `json:"channel,omitempty"`
	Channels   int            `json:"channels,omitempty"`
	Bits       int            `json:"bits,omitempty"`
	Reasons    []string       `json:"reasons,omitempty"`
	Sig        string         `json:"sig,omitempty"`
	At         int64          `json:"at,omitempty"`
	AnalyzedAt string         `json:"analyzed_at,omitempty"`
	Extra      map[string]any `json:"-"`
	present    uint16
}

const (
	losslessLevel      = presence.LosslessLevel
	losslessCutoff     = presence.LosslessCutoff
	losslessNyquist    = presence.LosslessNyquist
	losslessCliff      = presence.LosslessCliff
	losslessHF         = presence.LosslessHF
	losslessEffBits    = presence.LosslessEffBits
	losslessChannel    = presence.LosslessChannel
	losslessChannels   = presence.LosslessChannels
	losslessBits       = presence.LosslessBits
	losslessReasons    = presence.LosslessReasons
	losslessSig        = presence.LosslessSig
	losslessAt         = presence.LosslessAt
	losslessAnalyzedAt = presence.LosslessAnalyzedAt
	losslessAll        = presence.LosslessAll
)

// MarkComplete 标记所有标准字段都参与输出；直接构造的判定结论沿用旧 toObj 的完整字段集。
func (v *Lossless) MarkComplete() {
	if v != nil {
		v.SetPresenceBits(losslessAll)
	}
}

// Clone 深拷贝无损结论及未知扩展字段。
func (v *Lossless) Clone() *Lossless {
	if v == nil {
		return nil
	}
	cp := *v
	if v.Reasons != nil {
		cp.Reasons = append([]string(nil), v.Reasons...)
	}
	if v.Extra != nil {
		cp.Extra = CloneValue(v.Extra).(map[string]any)
	}
	return &cp
}

// HasReason 判断结论是否带指定线索码。
func (v *Lossless) HasReason(code string) bool {
	if v == nil {
		return false
	}
	for _, r := range v.Reasons {
		if r == code {
			return true
		}
	}
	return false
}

// IssueDetail 由存量结论重建问题描述，供扫描后复原 issue 使用。
func (v *Lossless) IssueDetail() string {
	if v != nil && v.CutoffHz > 0 {
		return fmt.Sprintf("疑似有损转码（内容止于 %.1fkHz）", v.CutoffHz/1000)
	}
	return "疑似有损转码（容器内编码为有损格式）"
}

// PresenceBits 返回无损结论的出现位。
func (v *Lossless) PresenceBits() uint16 { return v.present }

// SetPresenceBits 设置无损结论的出现位。
func (v *Lossless) SetPresenceBits(bits uint16) { v.present = bits }

// Manual 是曲目人工标记的固定字段集合（纯音乐 / 非双语 / 已处理）。
// 歌词指纹与时间戳随标记一起保存，歌词文件变化后由 fix.ApplyManual 判定失效。
// Extra 仅保存 unknown 历史键，保持旧对象 {} 的透传。
// 持久化/JSON 编解码收口在 internal/model/codec。
// typed-boundary: 未知扩展字段透传边界，Extra 仅保存未识别的历史/插件键
type Manual struct {
	Instrumental    bool
	InstrumentalAt  int64
	NotBilingual    bool
	NotBilingualSig string
	NotBilingualAt  int64
	Perfect         bool
	PerfectSig      string
	PerfectAt       int64
	Extra           map[string]any
	present         uint16
}

const (
	manualInstrumental    = presence.ManualInstrumental
	manualInstrumentalAt  = presence.ManualInstrumentalAt
	manualNotBilingual    = presence.ManualNotBilingual
	manualNotBilingualSig = presence.ManualNotBilingualSig
	manualNotBilingualAt  = presence.ManualNotBilingualAt
	manualPerfect         = presence.ManualPerfect
	manualPerfectSig      = presence.ManualPerfectSig
	manualPerfectAt       = presence.ManualPerfectAt
)

// Empty 表示没有任何人工标记。
func (m *Manual) Empty() bool {
	return m == nil || (!m.Instrumental && !m.NotBilingual && !m.Perfect && len(m.Extra) == 0)
}

// Clone 深拷贝人工标记及未知扩展字段。
func (m *Manual) Clone() *Manual {
	if m == nil {
		return nil
	}
	c := *m
	if m.Extra != nil {
		c.Extra = CloneValue(m.Extra).(map[string]any)
	}
	return &c
}

// Flag 读取某个标记位（供旧对象透传键查询）。
func (m *Manual) Flag(key string) bool {
	if m == nil {
		return false
	}
	switch key {
	case "instrumental":
		return m.Instrumental
	case "notbilingual":
		return m.NotBilingual
	case "perfect":
		return m.Perfect
	default:
		return core.Truthy(m.Extra[key])
	}
}

// HasPersistedOutput 判断 Manual 转成历史 manual 对象后是否非空（等价于旧 len(toMap())>0），
// 用于维护布尔兼容位，不涉及 map 编解码实现。
func (m *Manual) HasPersistedOutput() bool {
	if m == nil {
		return false
	}
	if len(m.Extra) > 0 || m.hasPresence() {
		return true
	}
	return m.Instrumental || m.InstrumentalAt != 0 ||
		m.NotBilingual || m.NotBilingualSig != "" || m.NotBilingualAt != 0 ||
		m.Perfect || m.PerfectSig != "" || m.PerfectAt != 0
}

func (m *Manual) hasPresence() bool { return m.present != 0 }

func (m *Manual) clearPresence(mask uint16) { m.present &^= mask }

// PresenceBits 返回人工标记的出现位。
func (m *Manual) PresenceBits() uint16 { return m.present }

// SetPresenceBits 设置人工标记的出现位。
func (m *Manual) SetPresenceBits(bits uint16) { m.present = bits }

// ClearInstrumental 清除纯音乐标记。
func (m *Manual) ClearInstrumental() {
	m.Instrumental = false
	m.InstrumentalAt = 0
	m.clearPresence(manualInstrumental | manualInstrumentalAt)
}

// ClearNotBilingual 清除非双语标记。
func (m *Manual) ClearNotBilingual() {
	m.NotBilingual = false
	m.NotBilingualSig = ""
	m.NotBilingualAt = 0
	m.clearPresence(manualNotBilingual | manualNotBilingualSig | manualNotBilingualAt)
}

// ClearPerfect 清除已处理标记。
func (m *Manual) ClearPerfect() {
	m.Perfect = false
	m.PerfectSig = ""
	m.PerfectAt = 0
	m.clearPresence(manualPerfect | manualPerfectSig | manualPerfectAt)
}
