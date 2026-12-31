package media

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
)

// M4A/M4B/MP4 标签写回。MP4 是长度前缀的 box 容器，改 ilst 会级联改变
// moov 的长度；若 moov 在 mdat 之前，mdat 整体后移，必须同步修正 stco/co64
// 里的绝对 chunk 偏移，否则音频数据位置错位、文件无法播放。
// 只在内存构建新的 moov；前缀、moov、后缀分段写入临时文件，失败不留半截文件。

type M4ABoxRef struct {
	Typ   string
	Start int // box 起始（含头）
	Body  int // payload 起始
	End   int // box 结束（不含）
}

func M4AParseBoxes(data []byte, start, end int) []M4ABoxRef {
	var out []M4ABoxRef
	for pos := start; pos+8 <= end; {
		typ, body, next, ok := MP4BoxAt(data, pos, end)
		if !ok {
			break
		}
		out = append(out, M4ABoxRef{Typ: typ, Start: pos, Body: body, End: next})
		pos = next
	}
	return out
}

func M4AFindBox(boxes []M4ABoxRef, typ string) *M4ABoxRef {
	for i := range boxes {
		if boxes[i].Typ == typ {
			return &boxes[i]
		}
	}
	return nil
}

// BuildM4ABox 用 32 位 size 构造一个 box（片段远小于 4GB）。
func BuildM4ABox(typ string, payload ...[]byte) []byte {
	var body []byte
	for _, p := range payload {
		body = append(body, p...)
	}
	out := make([]byte, 8)
	binary.BigEndian.PutUint32(out[0:4], uint32FromInt(8+len(body)))
	copy(out[4:8], typ)
	return append(out, body...)
}

func BuildM4ATextItem(typ, value string) []byte {
	hdr := make([]byte, 8)
	binary.BigEndian.PutUint32(hdr[0:4], 1) // 1 = UTF-8
	return BuildM4ABox(typ, BuildM4ABox("data", hdr, []byte(value)))
}

func BuildM4ACoverItem(cover []byte) []byte {
	normalized, mime, err := NormalizeCoverForEmbedding(cover)
	if err != nil {
		return nil
	}
	cover = normalized
	hdr := make([]byte, 8)
	code := uint32(13) // 13 = JPEG
	if mime == "image/png" {
		code = 14 // 14 = PNG
	}
	binary.BigEndian.PutUint32(hdr[0:4], code)
	return BuildM4ABox("covr", BuildM4ABox("data", hdr, cover))
}

// M4AItemReplacement 返回该 item 的新字节；replace=false 表示原样保留。
func M4AItemReplacement(typ string, updates map[string]string, cover []byte, lyrics *string, clearLyricLike bool) ([]byte, bool) {
	switch typ {
	case "\xa9nam":
		if v := updates["title"]; v != "" {
			return BuildM4ATextItem(typ, v), true
		}
	case "\xa9ART":
		if v := updates["artist"]; v != "" {
			return BuildM4ATextItem(typ, v), true
		}
	case "\xa9alb":
		if v := updates["album"]; v != "" {
			return BuildM4ATextItem(typ, v), true
		}
	case "aART":
		if v := updates["albumartist"]; v != "" {
			return BuildM4ATextItem(typ, v), true
		}
	case "covr":
		if len(cover) > 0 {
			return BuildM4ACoverItem(cover), true
		}
	case "\xa9lyr":
		if lyrics != nil && *lyrics != "" {
			return BuildM4ATextItem(typ, *lyrics), true
		}
		if clearLyricLike {
			return nil, true // 删除
		}
	}
	return nil, false
}

// BuildM4AILST 保留未涉及的 item，替换/追加要写的标签与封面。
// 源文件存在多个 ©lyr 或 covr 时只保留第一个，其余删除，避免写入重复歌词/封面。
func BuildM4AILST(data []byte, ilst *M4ABoxRef, updates map[string]string, cover []byte, lyrics *string, clearLyricLike bool) []byte {
	written := map[string]bool{}
	var payload []byte
	if ilst != nil {
		for _, it := range M4AParseBoxes(data, ilst.Body, ilst.End) {
			rep, replace := M4AItemReplacement(it.Typ, updates, cover, lyrics, clearLyricLike)
			if replace {
				if rep == nil {
					continue // 删除该项
				}
				if (it.Typ == "\xa9lyr" || it.Typ == "covr") && written[it.Typ] {
					continue // 源文件有多个歌词/封面 item 时只保留第一个，其余删除
				}
				payload = append(payload, rep...)
				written[it.Typ] = true
				continue
			}
			payload = append(payload, data[it.Start:it.End]...)
		}
	}
	for _, kv := range []struct{ typ, val string }{
		{"\xa9nam", updates["title"]}, {"\xa9ART", updates["artist"]}, {"\xa9alb", updates["album"]}, {"aART", updates["albumartist"]},
	} {
		if kv.val != "" && !written[kv.typ] {
			payload = append(payload, BuildM4ATextItem(kv.typ, kv.val)...)
		}
	}
	if len(cover) > 0 && !written["covr"] {
		payload = append(payload, BuildM4ACoverItem(cover)...)
	}
	if lyrics != nil && *lyrics != "" && !written["\xa9lyr"] {
		payload = append(payload, BuildM4ATextItem("\xa9lyr", *lyrics)...)
	}
	return BuildM4ABox("ilst", payload)
}

// m4aHandlerBox 生成标准 meta hdlr：version/flags + pre_defined + "mdir" +
// reserved("appl" + 8 零) + 空 C 字符串 name，共 25 字节 payload（总 box 33 字节）。
func m4aHandlerBox() []byte {
	payload := make([]byte, 25)
	copy(payload[8:12], "mdir")
	copy(payload[12:16], "appl")
	return BuildM4ABox("hdlr", payload)
}

func RebuildM4AMeta(data []byte, meta *M4ABoxRef, newIlst []byte) []byte {
	if meta == nil {
		// 没有 meta：造一个最小的 FullBox（version/flags + hdlr + ilst）。
		return BuildM4ABox("meta", make([]byte, 4), m4aHandlerBox(), newIlst)
	}
	inner := M4AMetaInnerStart(data, meta.Body, meta.End)
	if inner >= meta.End {
		return BuildM4ABox("meta", make([]byte, 4), m4aHandlerBox(), newIlst)
	}
	// 保留原 meta 风格：标准 FullBox 带着 version/flags 一起抄，裸 meta 则不带。
	var payload []byte
	if inner > meta.Body {
		payload = append(payload, data[meta.Body:inner]...)
	}
	found := false
	for _, c := range M4AParseBoxes(data, inner, meta.End) {
		if c.Typ == "ilst" {
			payload = append(payload, newIlst...)
			found = true
		} else {
			payload = append(payload, data[c.Start:c.End]...)
		}
	}
	if !found {
		payload = append(payload, newIlst...)
	}
	return BuildM4ABox("meta", payload)
}

func RebuildM4AWithChild(data []byte, parent *M4ABoxRef, childTyp string, newChild []byte, makeIfMissing func() []byte) []byte {
	if parent == nil {
		return makeIfMissing()
	}
	payload := append([]byte(nil), data[parent.Body:parent.End]...)
	// 若父节点本身就是 FullBox（meta 已单独处理），这里只处理普通容器。
	if off := M4AFindBox(M4AParseBoxes(data, parent.Body, parent.End), childTyp); off != nil {
		out := make([]byte, 0, len(payload)-(off.End-off.Start)+len(newChild))
		out = append(out, data[parent.Body:off.Start]...)
		out = append(out, newChild...)
		out = append(out, data[off.End:parent.End]...)
		return BuildM4ABox(parent.Typ, out)
	}
	return BuildM4ABox(parent.Typ, payload, newChild)
}

const maxInt64 = int64(^uint64(0) >> 1)

func addInt64(a, b int64) (int64, bool) {
	if b > 0 && a > maxInt64-b {
		return 0, false
	}
	if b < 0 && a < -maxInt64-1-b {
		return 0, false
	}
	return a + b, true
}

// IsM4AContainer 列出需要递归找 stco/co64 的容器，避免把 ilst item 误当容器。
func IsM4AContainer(typ string) bool {
	switch typ {
	case "moov", "trak", "mdia", "minf", "stbl", "edts", "dinf", "mvex", "moof", "traf":
		return true
	}
	return false
}

// patchM4AChunkOffsetsAtOrAfter 只调整原文件中位于 cutoff 之后的媒体偏移。
// 多 mdat 文件中，moov 变长不会移动位于它前面的 mdat，不能统一调整所有 chunk。
func patchM4AChunkOffsetsAtOrAfter(data []byte, start, end int, delta, cutoff int64) error {
	return PatchM4AChunkOffsetsInRange(data, start, end, delta, cutoff, 0)
}

// PatchM4AChunkOffsetsInRange 只调整原偏移位于 [cutoff, upper) 的媒体块；upper=0 表示不设上限。
// 32 位 stco 调整后溢出时返回错误，调用方必须中止写入，不能留下静默错位的偏移表。
func PatchM4AChunkOffsetsInRange(data []byte, start, end int, delta, cutoff, upper int64) error {
	if start < 0 || end > len(data) || start > end {
		return fmt.Errorf("M4A 偏移表范围非法（%d..%d，长度 %d）", start, end, len(data))
	}
	for pos := start; pos < end; {
		if pos+8 > end {
			// 容器尾不足一个 box 头：只有全 0 对齐填充才视为正常结束，
			// 其它残片说明偏移表被截断，继续写标签会提交错位偏移。
			if allZeroBytes(data[pos:end]) {
				break
			}
			return fmt.Errorf("M4A box 头被截断（偏移 %d，结束 %d）", pos, end)
		}
		typ, body, next, ok := MP4BoxAt(data, pos, end)
		if !ok {
			return fmt.Errorf("M4A box 结构损坏（偏移 %d，结束 %d）", pos, end)
		}
		switch typ {
		case "stco", "co64":
			if body+8 > next {
				return fmt.Errorf("M4A %s box 缺少条目数（偏移 %d）", typ, pos)
			}
			cnt := int(binary.BigEndian.Uint32(data[body+4 : body+8]))
			step := 4
			if typ == "co64" {
				step = 8
			}
			if cnt > (next-body-8)/step {
				return fmt.Errorf("M4A %s 条目数 %d 超出 box 范围", typ, cnt)
			}
			for i := 0; i < cnt; i++ {
				p := body + 8 + i*step
				if step == 4 {
					v := int64(binary.BigEndian.Uint32(data[p : p+4]))
					if v < cutoff || (upper != 0 && v >= upper) {
						continue
					}
					sum, ok := addInt64(v, delta)
					if !ok || sum < 0 || sum > int64(^uint32(0)) {
						return fmt.Errorf("M4A stco 偏移调整溢出（原偏移 %d，变化量 %d）", v, delta)
					}
					binary.BigEndian.PutUint32(data[p:p+4], uint32(sum))
				} else {
					raw := binary.BigEndian.Uint64(data[p : p+8])
					// 先按 uint64 做范围筛选，再转 int64 检查溢出：范围外的大偏移
					// 本来就不会被改动，不能因为它畸形就拒绝整次写标签。
					if cutoff > 0 && raw < uint64(cutoff) {
						continue
					}
					if upper > 0 && raw >= uint64(upper) {
						continue
					}
					if raw > uint64(maxInt64) {
						return fmt.Errorf("M4A co64 偏移超出可调整范围：%d", raw)
					}
					v := int64(raw)
					sum, ok := addInt64(v, delta)
					if !ok || sum < 0 {
						return fmt.Errorf("M4A co64 偏移调整溢出（原偏移 %d，变化量 %d）", v, delta)
					}
					binary.BigEndian.PutUint64(data[p:p+8], uint64FromInt64(sum))
				}
			}
		default:
			if IsM4AContainer(typ) {
				if err := PatchM4AChunkOffsetsInRange(data, body, next, delta, cutoff, upper); err != nil {
					return err
				}
			}
		}
		pos = next
	}
	return nil
}

func allZeroBytes(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}

// m4aWriter 是一次 M4A 写标签的状态：已打开的文件与定位到的 moov。
type m4aWriter struct {
	f        *os.File
	path     string
	fileSize int64
	moovStart,
	moovEnd int64
	moovData []byte
	moov     *M4ABoxRef
}

func UpdateM4ATags(path string, updates map[string]string, lyrics *string, clearLyricLike bool, cover []byte) error {
	if len(cover) > 0 {
		normalized, _, err := NormalizeCoverForEmbedding(cover)
		if err != nil {
			return err
		}
		cover = normalized
	}
	f, err := os.Open(path) // #nosec G304 -- path 为已入库音频文件，API 层入口已做音乐根目录校验
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	w := &m4aWriter{f: f, path: path, fileSize: st.Size()}
	if err := w.locate(); err != nil {
		return err
	}
	newMoov := w.rebuild(updates, cover, lyrics, clearLyricLike)
	// moov 变长会把它之后的所有数据后移；无论 moov 前面是否已有 mdat，
	// 原绝对偏移 >= moovEnd 的 chunk 都必须同步加上 delta。
	if delta := int64(len(newMoov)) - int64(w.moovEnd-w.moovStart); delta != 0 {
		if err := patchM4AChunkOffsetsAtOrAfter(newMoov, 0, len(newMoov), delta, w.moovEnd); err != nil {
			return err
		}
	}
	return w.commit(newMoov)
}

// locate 只扫顶层 box 头定位 moov，再把 moov 读进来；不把整首音频读进内存。
func (w *m4aWriter) locate() error {
	for pos := int64(0); pos+8 <= w.fileSize; {
		typ, _, next, ok := readMP4BoxHeaderAt(w.f, pos, w.fileSize)
		if !ok {
			break
		}
		if typ == "moov" {
			w.moovStart, w.moovEnd = pos, next
		}
		pos = next
	}
	if w.moovStart == 0 && w.moovEnd == 0 {
		return errors.New("M4A 缺少 moov 容器，无法写标签")
	}
	if w.moovEnd-w.moovStart > maxM4AMoovBytes {
		return errors.New("M4A moov 过大，拒绝整块读入")
	}
	w.moovData = make([]byte, w.moovEnd-w.moovStart)
	if _, err := w.f.ReadAt(w.moovData, w.moovStart); err != nil {
		return err
	}
	w.moov = M4AFindBox(M4AParseBoxes(w.moovData, 0, len(w.moovData)), "moov")
	if w.moov == nil {
		return errors.New("M4A 缺少 moov 容器，无法写标签")
	}
	return nil
}

// rebuild 重建带新标签的 moov：找到（必要时新建）udta/meta/ilst，再逐层替换。
func (w *m4aWriter) rebuild(updates map[string]string, cover []byte, lyrics *string, clearLyricLike bool) []byte {
	var udta, meta, ilst *M4ABoxRef
	udta = M4AFindBox(M4AParseBoxes(w.moovData, w.moov.Body, w.moov.End), "udta")
	if udta != nil {
		meta = M4AFindBox(M4AParseBoxes(w.moovData, udta.Body, udta.End), "meta")
	}
	// QuickTime 风格封装把 meta 直接挂在 moov 下（没有 udta）。旧逻辑只在 udta
	// 里找 meta，找不到就新建一份 udta/meta/ilst，于是 moov 下原有的 meta 与
	// 新建的那份并存：读取拿到第一份旧值，回读校验永远对不上。
	moovMeta := false
	if meta == nil {
		meta = M4AFindBox(M4AParseBoxes(w.moovData, w.moov.Body, w.moov.End), "meta")
		moovMeta = meta != nil
	}
	if meta != nil {
		if inner := M4AMetaInnerStart(w.moovData, meta.Body, meta.End); inner < meta.End {
			ilst = M4AFindBox(M4AParseBoxes(w.moovData, inner, meta.End), "ilst")
		}
	}
	newIlst := BuildM4AILST(w.moovData, ilst, updates, cover, lyrics, clearLyricLike)
	newMeta := RebuildM4AMeta(w.moovData, meta, newIlst)
	if moovMeta {
		// 已有 moov/meta：原地替换，不再追加 udta，避免文件里出现两份标签。
		return RebuildM4AWithChild(w.moovData, w.moov, "meta", newMeta, func() []byte {
			return BuildM4ABox("moov", newMeta)
		})
	}
	newUdta := RebuildM4AWithChild(w.moovData, udta, "meta", newMeta, func() []byte {
		return BuildM4ABox("udta", newMeta)
	})
	return RebuildM4AWithChild(w.moovData, w.moov, "udta", newUdta, func() []byte {
		return BuildM4ABox("moov", newUdta)
	})
}

// commit 前缀、新 moov、后缀直接流式写到临时文件，不再构造完整输出副本。
func (w *m4aWriter) commit(newMoov []byte) error {
	return writeAtomicStream(w.path, func(out io.Writer) error {
		if w.moovStart > 0 {
			if _, err := io.Copy(out, io.NewSectionReader(w.f, 0, w.moovStart)); err != nil {
				return err
			}
		}
		if _, err := out.Write(newMoov); err != nil {
			return err
		}
		if w.fileSize > w.moovEnd {
			if _, err := io.Copy(out, io.NewSectionReader(w.f, w.moovEnd, w.fileSize-w.moovEnd)); err != nil {
				return err
			}
		}
		// Windows 不允许 rename 覆盖仍打开的目标文件；读完源文件后必须显式
		// 关闭，writeAtomicStream 才能把临时文件原子替换上去。
		return w.f.Close()
	})
}

// M4ATopLevelBoxes 只扫描文件顶层 box 头，不读取 box 内容。
// 用于大 M4A 的流式重排：调用方按 Start/Body/End 自行分段读取。
func M4ATopLevelBoxes(f *os.File, fileSize int64) []M4ABoxRef {
	var out []M4ABoxRef
	for pos := int64(0); pos+8 <= fileSize; {
		typ, body, next, ok := readMP4BoxHeaderAt(f, pos, fileSize)
		if !ok {
			break
		}
		out = append(out, M4ABoxRef{Typ: typ, Start: int(pos), Body: int(body), End: int(next)})
		pos = next
	}
	return out
}

// needsM4ANormalize 判断是否缺少库能稳定读取的 udta/meta/ilst 路径。
// 只做结构判断，不改标签；最小容器在交给 hanxi/tag 前先补标准布局。
func needsM4ANormalize(path string) (bool, error) {
	f, err := os.Open(path) // #nosec G304 -- path 为本次写入的 staging 文件
	if err != nil {
		return false, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return false, err
	}
	fileSize := st.Size()

	// 只扫顶层 box 头定位 moov，不把整个 staging 文件读进内存。
	var moovStart, moovEnd int64
	for pos := int64(0); pos+8 <= fileSize; {
		typ, _, next, ok := readMP4BoxHeaderAt(f, pos, fileSize)
		if !ok {
			break
		}
		if typ == "moov" {
			moovStart, moovEnd = pos, next
		}
		pos = next
	}
	if moovStart == 0 && moovEnd == 0 {
		// 缺 moov 不是补 meta 能修的，交给库返回明确错误。
		return false, nil
	}
	if moovEnd-moovStart > maxM4AMoovBytes {
		return false, errors.New("M4A moov 过大，拒绝整块读入")
	}
	data := make([]byte, moovEnd-moovStart)
	if _, err := f.ReadAt(data, moovStart); err != nil {
		return false, err
	}
	moov := M4AFindBox(M4AParseBoxes(data, 0, len(data)), "moov")
	if moov == nil {
		// 缺 moov 不是补 meta 能修的，交给库返回明确错误。
		return false, nil
	}
	udta := M4AFindBox(M4AParseBoxes(data, moov.Body, moov.End), "udta")
	if udta == nil {
		return true, nil
	}
	meta := M4AFindBox(M4AParseBoxes(data, udta.Body, udta.End), "meta")
	if meta == nil {
		return true, nil
	}
	inner := M4AMetaInnerStart(data, meta.Body, meta.End)
	if inner >= meta.End {
		return true, nil
	}
	if M4AFindBox(M4AParseBoxes(data, inner, meta.End), "ilst") == nil {
		return true, nil
	}
	return false, nil
}

// normalizeM4AContainer 只补容器结构，不写业务标签：
// 复用旧 writer 的 box 重建和 stco/co64 修正，把 staging 变成库能稳定读写的布局。
func normalizeM4AContainer(path string) error {
	return UpdateM4ATags(path, nil, nil, false, nil)
}
