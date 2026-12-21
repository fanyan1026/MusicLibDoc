// Package notify 负责入库与失败通知收件人解析和发送。
package notify

// 通知收件人列表解析：支持「名字 <地址>」、逗号和分号分隔，纯名字丢弃。

import "strings"

// SplitNotifyList 切分收件人列表。分隔符只认逗号/分号/换行：空格以前也当分隔，
// 「张三 <zs@x.com>」会被拆成「张三」和「<zs@x.com>」两个非法收件人，
// SMTP 直接报错。尖括号里取地址，括号外的纯名字丢弃。
func SplitNotifyList(s string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n' || r == '\r'
	}) {
		out = append(out, splitAddrToken(part)...)
	}
	return out
}

// splitAddrToken 从一个「可能带显示名」的片段里取地址。
func splitAddrToken(part string) []string {
	part = strings.TrimSpace(part)
	if part == "" {
		return nil
	}
	if i := strings.Index(part, "<"); i >= 0 {
		if j := strings.Index(part[i:], ">"); j > 0 {
			addr := strings.TrimSpace(part[i+1 : i+j])
			rest := strings.TrimSpace(part[:i] + " " + part[i+j+1:])
			out := splitAddrToken(rest)
			if addr != "" {
				out = append([]string{addr}, out...)
			}
			return out
		}
	}
	// 没有尖括号：只保留带 @ 的片段，名字部分不能当收件人。
	var out []string
	for _, f := range strings.Fields(part) {
		if strings.Contains(f, "@") {
			out = append(out, f)
		}
	}
	if len(out) == 0 && strings.Contains(part, "@") {
		out = append(out, part)
	}
	return out
}
