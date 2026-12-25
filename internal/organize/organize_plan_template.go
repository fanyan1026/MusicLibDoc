package organize

// 路径模板渲染：占位符替换、层内裁剪与文件名净化。
import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// RenderPath 渲染模板并按 "/" 分层。空层（字段缺失）直接丢掉，
// 不会留下 "//" 或者一个名为 "" 的目录。
func RenderPath(tpl string, vars map[string]string) []string {
	var out []string
	for _, layer := range strings.Split(tpl, "/") {
		s := trimLayerEdges(renderLayer(layer, vars))
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		// 变量值里可能自带层级：{分类} 渲染成「华语/女歌手」时按 / 再拆成两层，
		// 这样「地区 → 性别」这种固定细分不必改动用户的模板。
		for _, part := range strings.Split(s, "/") {
			if part = strings.TrimSpace(part); part != "" {
				out = append(out, part)
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	// 目录层最后才清洗，文件名由调用方清洗（要保留扩展名判断）。
	for i := 0; i < len(out)-1; i++ {
		out[i] = SafeName(out[i])
	}
	return out
}

var placeholderRe = regexp.MustCompile(`\{([^{}:]+)(?::([0-9]+))?\}`)

func renderLayer(layer string, vars map[string]string) string {
	// 先处理 {曲号:02} 这类补零写法，其余占位符直接替换。
	return placeholderRe.ReplaceAllStringFunc(layer, func(m string) string {
		sub := placeholderRe.FindStringSubmatch(m)
		name := strings.TrimSpace(sub[1])
		v := vars[name]
		if len(sub) >= 3 && sub[2] != "" {
			n, err := strconv.Atoi(sub[2])
			if err == nil {
				if num, ok := toInt(v); ok {
					return fmt.Sprintf("%0*d", n, num)
				}
			}
		}
		return v
	})
}

// trimLayerEdges 收掉因字段缺失而残留的分隔符。
// "{年} - {专辑}" 在年为空时应得到 "专辑"，而不是 " - 专辑" 这种畸形目录名；
// 同理 "{曲号} - {歌名}" 在无音轨号时得到 "歌名"。
var leadSepRe = regexp.MustCompile(`^[-–—._]+\s*`)

// 空括号：模板写成 "{专辑} ({年})" 时，年份缺失会留下 "专辑 ()"。
// 括号里什么都没剩，就把整段括号连同前面的空格一起去掉。
var emptyBracketRe = regexp.MustCompile(`\s*(?:\[\s*\]|\(\s*\)|（\s*）|【\s*】)`)
var tailSepRe = regexp.MustCompile(`\s*[-–—]+$`)

func trimLayerEdges(s string) string {
	s = emptyBracketRe.ReplaceAllString(s, "")
	s = strings.TrimSpace(s)
	s = leadSepRe.ReplaceAllString(s, "")
	s = tailSepRe.ReplaceAllString(s, "")
	s = regexp.MustCompile(`\s{2,}`).ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}
func toInt(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	return n, true
}

// SafeName 清洗单个目录层或文件名主体。
// NAS 上这些字符在 SMB / 回收站 / Windows 客户端上都会出问题，宁可提前换掉。
func SafeName(s string) string {
	s = unsafeRe.ReplaceAllString(s, "_")
	// 连续空白压成一个，避免 "  A  -  B" 这种由空标签拼出来的畸形名。
	s = regexp.MustCompile(`\s+`).ReplaceAllString(s, " ")
	s = strings.TrimSpace(s)
	s = strings.Trim(s, ".")
	// 去掉首尾点号后可能重新露出空格（"名字 ." → "名字 "），必须再收一次；
	// 否则 Windows/SMB 会把尾随空格静默裁掉，算出的目标路径与实际落盘不一致。
	s = strings.TrimSpace(s)
	// 目录层限长：Linux 单层 255 字节，中文一个字 3 字节，按字节截而不是按字数。
	s = truncateBytes(s, 180)
	// 截断点可能正好落在空格/点号上，同样不能留下尾随空格或点号。
	s = strings.TrimRight(s, ". ")
	if s == "" {
		return "_"
	}
	// Windows 保留名（CON/NUL/COM1…）在建目录/文件时永远失败，等于该曲目
	// 再也入不了库。加下划线前缀是唯一不改变可读性的办法。
	if core.IsWindowsReservedName(s) {
		s = "_" + s
	}
	return s
}

func truncateBytes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	var b strings.Builder
	n := 0
	for _, r := range s {
		// 留一个字符的余量，避免刚好卡在 UTF-8 边界。
		if n+len(string(r)) > max {
			break
		}
		b.WriteRune(r)
		n += len(string(r))
	}
	return b.String()
}
