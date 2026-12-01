package main

import (
	"encoding/binary"
	"errors"
	"os"
)

// M4A/M4B/MP4 标签写回。MP4 是长度前缀的 box 容器，改 ilst 会级联改变
// moov 的长度；若 moov 在 mdat 之前，mdat 整体后移，必须同步修正 stco/co64
// 里的绝对 chunk 偏移，否则音频数据位置错位、文件无法播放。
// 全程先在内存构建完整字节再原子替换，配合调用方的备份，失败不留半截文件。

type m4aBoxRef struct {
	typ   string
	start int // box 起始（含头）
	body  int // payload 起始
	end   int // box 结束（不含）
}

func m4aParseBoxes(data []byte, start, end int) []m4aBoxRef {
	var out []m4aBoxRef
	for pos := start; pos+8 <= end; {
		typ, body, next, ok := mp4BoxAt(data, pos, end)
		if !ok {
			break
		}
		out = append(out, m4aBoxRef{typ: typ, start: pos, body: body, end: next})
		pos = next
	}
	return out
}

func m4aFindBox(boxes []m4aBoxRef, typ string) *m4aBoxRef {
	for i := range boxes {
		if boxes[i].typ == typ {
			return &boxes[i]
		}
	}
	return nil
}

// buildM4ABox 用 32 位 size 构造一个 box（片段远小于 4GB）。
func buildM4ABox(typ string, payload ...[]byte) []byte {
	var body []byte
	for _, p := range payload {
		body = append(body, p...)
	}
	out := make([]byte, 8)
	binary.BigEndian.PutUint32(out[0:4], uint32(8+len(body)))
	copy(out[4:8], typ)
	return append(out, body...)
}

func buildM4ATextItem(typ, value string) []byte {
	hdr := make([]byte, 8)
	binary.BigEndian.PutUint32(hdr[0:4], 1) // 1 = UTF-8
	return buildM4ABox(typ, buildM4ABox("data", hdr, []byte(value)))
}

func buildM4ACoverItem(cover []byte) []byte {
	hdr := make([]byte, 8)
	code := uint32(13) // 13 = JPEG
	if len(cover) >= 4 && cover[0] == 0x89 && cover[1] == 'P' && cover[2] == 'N' && cover[3] == 'G' {
		code = 14 // 14 = PNG
	}
	binary.BigEndian.PutUint32(hdr[0:4], code)
	return buildM4ABox("covr", buildM4ABox("data", hdr, cover))
}

// m4aItemReplacement 返回该 item 的新字节；replace=false 表示原样保留。
func m4aItemReplacement(typ string, updates map[string]string, cover []byte, lyrics *string, clearLyricLike bool) ([]byte, bool) {
	switch typ {
	case "\xa9nam":
		if v := updates["title"]; v != "" {
			return buildM4ATextItem(typ, v), true
		}
	case "\xa9ART":
		if v := updates["artist"]; v != "" {
			return buildM4ATextItem(typ, v), true
		}
	case "\xa9alb":
		if v := updates["album"]; v != "" {
			return buildM4ATextItem(typ, v), true
		}
	case "covr":
		if len(cover) > 0 {
			return buildM4ACoverItem(cover), true
		}
	case "\xa9lyr":
		if lyrics != nil && *lyrics != "" {
			return buildM4ATextItem(typ, *lyrics), true
		}
		if clearLyricLike {
			return nil, true // 删除
		}
	}
	return nil, false
}

// buildM4AILST 保留未涉及的 item，替换/追加要写的标签与封面。
func buildM4AILST(data []byte, ilst *m4aBoxRef, updates map[string]string, cover []byte, lyrics *string, clearLyricLike bool) []byte {
	written := map[string]bool{}
	var payload []byte
	if ilst != nil {
		for _, it := range m4aParseBoxes(data, ilst.body, ilst.end) {
			rep, replace := m4aItemReplacement(it.typ, updates, cover, lyrics, clearLyricLike)
			if replace {
				if rep == nil {
					continue // 删除该项
				}
				payload = append(payload, rep...)
				written[it.typ] = true
				continue
			}
			payload = append(payload, data[it.start:it.end]...)
		}
	}
	for _, kv := range []struct{ typ, val string }{
		{"\xa9nam", updates["title"]}, {"\xa9ART", updates["artist"]}, {"\xa9alb", updates["album"]},
	} {
		if kv.val != "" && !written[kv.typ] {
			payload = append(payload, buildM4ATextItem(kv.typ, kv.val)...)
		}
	}
	if len(cover) > 0 && !written["covr"] {
		payload = append(payload, buildM4ACoverItem(cover)...)
	}
	if lyrics != nil && *lyrics != "" && !written["\xa9lyr"] {
		payload = append(payload, buildM4ATextItem("\xa9lyr", *lyrics)...)
	}
	return buildM4ABox("ilst", payload)
}

func rebuildM4AMeta(data []byte, meta *m4aBoxRef, newIlst []byte) []byte {
	if meta == nil {
		// 没有 meta：造一个最小的 FullBox（version/flags + hdlr + ilst）。
		return buildM4ABox("meta", make([]byte, 4), buildM4ABox("hdlr", make([]byte, 8)), newIlst)
	}
	inner := m4aMetaInnerStart(data, meta.body, meta.end)
	if inner >= meta.end {
		return buildM4ABox("meta", make([]byte, 4), newIlst)
	}
	// 保留原 meta 风格：标准 FullBox 带着 version/flags 一起抄，裸 meta 则不带。
	var payload []byte
	if inner > meta.body {
		payload = append(payload, data[meta.body:inner]...)
	}
	found := false
	for _, c := range m4aParseBoxes(data, inner, meta.end) {
		if c.typ == "ilst" {
			payload = append(payload, newIlst...)
			found = true
		} else {
			payload = append(payload, data[c.start:c.end]...)
		}
	}
	if !found {
		payload = append(payload, newIlst...)
	}
	return buildM4ABox("meta", payload)
}

func rebuildM4AWithChild(data []byte, parent *m4aBoxRef, childTyp string, newChild []byte, makeIfMissing func() []byte) []byte {
	if parent == nil {
		return makeIfMissing()
	}
	payload := append([]byte(nil), data[parent.body:parent.end]...)
	// 若父节点本身就是 FullBox（meta 已单独处理），这里只处理普通容器。
	if off := m4aFindBox(m4aParseBoxes(data, parent.body, parent.end), childTyp); off != nil {
		out := make([]byte, 0, len(payload)-(off.end-off.start)+len(newChild))
		out = append(out, data[parent.body:off.start]...)
		out = append(out, newChild...)
		out = append(out, data[off.end:parent.end]...)
		return buildM4ABox(parent.typ, out)
	}
	return buildM4ABox(parent.typ, payload, newChild)
}

// isM4AContainer 列出需要递归找 stco/co64 的容器，避免把 ilst item 误当容器。
func isM4AContainer(typ string) bool {
	switch typ {
	case "moov", "trak", "mdia", "minf", "stbl", "edts", "dinf", "mvex", "moof", "traf":
		return true
	}
	return false
}

// patchM4AChunkOffsets 对 moov 内所有 stco/co64 的绝对偏移加 delta。
func patchM4AChunkOffsets(data []byte, start, end int, delta int64) {
	for pos := start; pos+8 <= end; {
		typ, body, next, ok := mp4BoxAt(data, pos, end)
		if !ok {
			return
		}
		switch typ {
		case "stco", "co64":
			if body+8 <= next {
				cnt := int(binary.BigEndian.Uint32(data[body+4 : body+8]))
				step := 4
				if typ == "co64" {
					step = 8
				}
				for i := 0; i < cnt && body+8+(i+1)*step <= next; i++ {
					p := body + 8 + i*step
					if step == 4 {
						v := int64(binary.BigEndian.Uint32(data[p : p+4]))
						binary.BigEndian.PutUint32(data[p:p+4], uint32(v+delta))
					} else {
						v := int64(binary.BigEndian.Uint64(data[p : p+8]))
						binary.BigEndian.PutUint64(data[p:p+8], uint64(v+delta))
					}
				}
			}
		default:
			if isM4AContainer(typ) {
				patchM4AChunkOffsets(data, body, next, delta)
			}
		}
		pos = next
	}
}

func updateM4ATags(path string, updates map[string]string, lyrics *string, clearLyricLike bool, cover []byte) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	top := m4aParseBoxes(data, 0, len(data))
	moov := m4aFindBox(top, "moov")
	if moov == nil {
		return errors.New("M4A 缺少 moov 容器，无法写标签")
	}

	var udta, meta, ilst *m4aBoxRef
	if u := m4aFindBox(m4aParseBoxes(data, moov.body, moov.end), "udta"); u != nil {
		udta = u
		if m := m4aFindBox(m4aParseBoxes(data, udta.body, udta.end), "meta"); m != nil {
			meta = m
			if inner := m4aMetaInnerStart(data, meta.body, meta.end); inner < meta.end {
				ilst = m4aFindBox(m4aParseBoxes(data, inner, meta.end), "ilst")
			}
		}
	}

	newIlst := buildM4AILST(data, ilst, updates, cover, lyrics, clearLyricLike)
	newMeta := rebuildM4AMeta(data, meta, newIlst)
	newUdta := rebuildM4AWithChild(data, udta, "meta", newMeta, func() []byte {
		return buildM4ABox("udta", newMeta)
	})
	newMoov := rebuildM4AWithChild(data, moov, "udta", newUdta, func() []byte {
		// moov 上面已判空，此分支当前不可达；保留正确的语义以防后续改动。
		return buildM4ABox("moov", newUdta)
	})

	// moov 在 mdat 之前时，moov 变长会把 mdat 整体后移，必须修正绝对 chunk 偏移。
	moovBeforeMdat := false
	for _, b := range top {
		if b.typ == "mdat" && moov.start < b.start {
			moovBeforeMdat = true
		}
	}
	delta := int64(len(newMoov)) - int64(moov.end-moov.start)
	if moovBeforeMdat && delta != 0 {
		patchM4AChunkOffsets(newMoov, 0, len(newMoov), delta)
	}

	out := make([]byte, 0, len(data)+int(delta))
	out = append(out, data[:moov.start]...)
	out = append(out, newMoov...)
	out = append(out, data[moov.end:]...)
	return writeAtomic(path, out)
}
