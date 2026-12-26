package media

// DSF / DFF（DSD）读取：扫描、内嵌标签与封面解析。
// 浏览器不能直接播放 DSD，试听由 httpapi 转码成 mp3；这里只负责读取规格和 ID3。

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

func parseID3Tag(data []byte, info *AudioInfo) {
	if len(data) < 10 || string(data[:3]) != "ID3" {
		return
	}
	ver := data[3]
	size := Syncsafe(data[6:10])
	if size < 0 {
		return
	}
	end := 10 + size
	if ver >= 4 && data[5]&0x10 != 0 {
		end += 10
	}
	if end > len(data) {
		end = len(data)
	}
	if end <= 10 {
		return
	}
	ParseID3WithHeader(data[10:end], ver, data[5], info)
}

// id3MaxRead 是 ID3 标签读取上限：size 字段损坏时 syncsafe 上限约 256MB，
// 一次性分配会把小内存的 fnOS 机器直接 OOM。
const id3MaxRead = 32 << 20

// readID3At 从指定偏移读取一个完整的 ID3v2 标签。偏移/长度都按实际文件大小
// 校验，避免相信 DSF 头里可能未回填的 fileSize。
func readID3At(f *os.File, offset, fileSize int64) ([]byte, bool) {
	if offset < 0 || offset+10 > fileSize {
		return nil, false
	}
	head := make([]byte, 10)
	if _, err := f.ReadAt(head, offset); err != nil || string(head[:3]) != "ID3" {
		return nil, false
	}
	need := int64(10 + Syncsafe(head[6:10]))
	if head[3] >= 4 && head[5]&0x10 != 0 {
		need += 10 // ID3v2.4 footer
	}
	// size 字段损坏时 syncsafe 上限约 256MB，一次性分配会在 1–2GB 的机器上
	// 直接 OOM；与 Ogg 头部扫描、DFF 的 ID3 块一样封顶 32MB。
	if need > id3MaxRead {
		need = id3MaxRead
	}
	if need > fileSize-offset {
		need = fileSize - offset
	}
	tag := make([]byte, need)
	if _, err := f.ReadAt(tag, offset); err != nil {
		return nil, false
	}
	return tag, true
}

// readID3Strict 严格读取从 offset 开始的完整 ID3v2 标签：头部损坏、版本非法、
// 长度越界或声明长度超过文件尾部都返回错误，不能静默当成“没有标签”。
func readID3Strict(f *os.File, offset, fileSize int64) ([]byte, error) {
	if offset < 0 || offset+10 > fileSize {
		return nil, fmt.Errorf("ID3 标签偏移越界（%d，文件 %d 字节）", offset, fileSize)
	}
	head := make([]byte, 10)
	if _, err := f.ReadAt(head, offset); err != nil {
		return nil, err
	}
	if string(head[:3]) != "ID3" {
		return nil, errors.New("偏移处不是 ID3 标签")
	}
	ver := head[3]
	if ver < 2 || ver > 4 {
		return nil, fmt.Errorf("不支持或损坏的 ID3 版本 2.%d", ver)
	}
	size := int64(Syncsafe(head[6:10]))
	if size < 0 {
		return nil, errors.New("ID3 标签长度字段损坏")
	}
	need := 10 + size
	if ver >= 4 && head[5]&0x10 != 0 {
		need += 10
	}
	if need > id3MaxRead {
		return nil, fmt.Errorf("ID3 标签过大（%d 字节）", need)
	}
	if need > fileSize-offset {
		return nil, fmt.Errorf("ID3 标签不完整（声明 %d 字节，剩余 %d 字节）", need, fileSize-offset)
	}
	tag := make([]byte, need)
	if _, err := f.ReadAt(tag, offset); err != nil {
		return nil, err
	}
	return tag, nil
}

const (
	trailingID3Chunk   = 64 << 10
	trailingID3Overlap = 10
)

// trailingID3HeaderNeed 校验 10 字节 ID3v2 头并返回标签总长度（含头/尾）。
// 校验保留位与 syncsafe 高位，避免随机音频数据里的 "ID3" 被误判。
func trailingID3HeaderNeed(h []byte) (int64, bool) {
	if len(h) < 10 || !bytes.Equal(h[:3], []byte("ID3")) {
		return 0, false
	}
	ver := h[3]
	if ver < 2 || ver > 4 || h[4] != 0 {
		return 0, false
	}
	flags := h[5]
	if (ver == 2 && flags&0x3F != 0) || (ver == 3 && flags&0x1F != 0) || (ver == 4 && flags&0x0F != 0) {
		return 0, false
	}
	for _, b := range h[6:10] {
		if b&0x80 != 0 {
			return 0, false
		}
	}
	need := 10 + int64(Syncsafe(h[6:10]))
	if ver >= 4 && flags&0x10 != 0 {
		need += 10
	}
	return need, true
}

// trailingID3ScanChunk 在单个 64KB 缓冲区里从后往前找以 EOF 结束的 ID3 标签。
// 合法头但声明长度超过剩余字节时返回截断错误，保持与旧版严格口径一致。
func trailingID3ScanChunk(buf []byte, start, fileSize int64) (int64, error) {
	if len(buf) < 10 {
		return -1, nil
	}
	limit := len(buf) - 10
	for limit >= 0 {
		idx := bytes.LastIndex(buf[:limit+3], []byte("ID3"))
		if idx < 0 {
			return -1, nil
		}
		if need, ok := trailingID3HeaderNeed(buf[idx : idx+10]); ok {
			abs := start + int64(idx)
			if abs+need == fileSize {
				return abs, nil
			}
			if abs+need > fileSize {
				return -1, fmt.Errorf("ID3 标签不完整（偏移 %d，声明 %d 字节，剩余 %d 字节）", abs, need, fileSize-abs)
			}
		}
		if idx == 0 {
			return -1, nil
		}
		limit = idx - 1
	}
	return -1, nil
}

// trailingID3OffsetStrict 在文件末尾 32MB 内按 64KB 分块反向扫描，块间保留
// 10 字节重叠覆盖跨块标签头；命中即停，只接受恰好结束于 EOF 的标签。
func trailingID3OffsetStrict(f *os.File, fileSize int64) (int64, error) {
	if fileSize < 10 {
		return -1, nil
	}
	windowStart := fileSize - int64(id3MaxRead)
	if windowStart < 0 {
		windowStart = 0
	}
	buf := make([]byte, trailingID3Chunk+trailingID3Overlap)
	end := fileSize
	for {
		start := end - trailingID3Chunk
		if start < windowStart {
			start = windowStart
		}
		n := int(end - start)
		if n <= 0 {
			break
		}
		if _, err := f.ReadAt(buf[:n], start); err != nil {
			return -1, err
		}
		off, err := trailingID3ScanChunk(buf[:n], start, fileSize)
		if err != nil || off >= 0 {
			return off, err
		}
		if start == windowStart {
			break
		}
		end = start + trailingID3Overlap
	}
	return -1, nil
}

// ReadDSF 读取 Sony DSF：DSD 头 + fmt 块，ID3 标签位置由文件头 metadata pointer 指定。
func ReadDSF(path string) (*AudioInfo, error) {
	f, err := os.Open(path) // #nosec G304 -- path 为已入库音频文件，API 层入口已做音乐根目录校验
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	hdr := make([]byte, 28)
	if _, err := io.ReadFull(f, hdr); err != nil || string(hdr[:4]) != "DSD " {
		return nil, errors.New("不是有效的 DSF 文件")
	}
	// DSF 头的 fileSize 可能被第三方工具漏回填；标签读取一律以实际文件大小为准。
	actualSize := st.Size()
	metaPtr := int64FromUint64(binary.LittleEndian.Uint64(hdr[20:28]))

	fmtb := make([]byte, 52)
	if _, err := io.ReadFull(f, fmtb); err != nil || string(fmtb[:4]) != "fmt " {
		return nil, errors.New("DSF 缺少 fmt 块")
	}
	info := &AudioInfo{
		Path:    path,
		Format:  "dsf",
		Codec:   "dsd_lsbf",
		Bits:    1,
		Size:    st.Size(),
		MTime:   st.ModTime().Unix(),
		Mp3Text: map[string]string{},
	}
	info.Channels = int(binary.LittleEndian.Uint32(fmtb[24:28]))
	info.Rate = int(binary.LittleEndian.Uint32(fmtb[28:32]))
	bits := int(binary.LittleEndian.Uint32(fmtb[32:36]))
	if bits > 0 && bits < 32 {
		info.Bits = bits
	}
	samples := binary.LittleEndian.Uint64(fmtb[36:44])
	if info.Rate > 0 && samples > 0 {
		info.Duration = float64(samples) / float64(info.Rate)
	}
	if err := readDSFTags(f, info, metaPtr, actualSize); err != nil {
		return nil, err
	}
	return info, nil
}

// readDSFTags 按文件头 metadata pointer 或文件尾 ID3 解析 DSF 标签；
// 截断/损坏必须报错，不能静默返回空标签。
func readDSFTags(f *os.File, info *AudioInfo, metaPtr, actualSize int64) error {
	var tag []byte
	var metaErr error
	switch {
	case metaPtr > 0 && metaPtr < actualSize:
		tag, metaErr = readID3Strict(f, metaPtr, actualSize)
	case metaPtr > actualSize:
		metaErr = fmt.Errorf("metadata pointer %d 超出文件大小 %d", metaPtr, actualSize)
	}
	if len(tag) > 0 {
		parseID3Tag(tag, info)
		return nil
	}
	off, terr := trailingID3OffsetStrict(f, actualSize)
	if terr != nil {
		return fmt.Errorf("DSF 尾部 ID3 标签解析失败：%w", terr)
	}
	if off < 0 {
		if metaErr != nil {
			return fmt.Errorf("DSF 元数据解析失败：%w", metaErr)
		}
		return nil
	}
	tag, err := readID3Strict(f, off, actualSize)
	if err != nil {
		return fmt.Errorf("DSF 尾部 ID3 标签解析失败：%w", err)
	}
	parseID3Tag(tag, info)
	return nil
}

func parseDFFProp(body []byte, info *AudioInfo) {
	if len(body) < 4 || string(body[:4]) != "SND " {
		return
	}
	pos := 4
	for pos+12 <= len(body) {
		id := string(body[pos : pos+4])
		rawSize := binary.BigEndian.Uint64(body[pos+4 : pos+12])
		start := pos + 12
		remaining := len(body) - start
		if remaining < 0 || rawSize > uint64FromInt(remaining) {
			break
		}
		size := intFromUint64(rawSize)
		switch id {
		case "FS  ":
			if size >= 4 {
				info.Rate = int(binary.BigEndian.Uint32(body[start : start+4]))
			}
		case "CHNL":
			if size >= 2 {
				info.Channels = int(binary.BigEndian.Uint16(body[start : start+2]))
			}
		case "CMPR":
			if size >= 4 {
				switch string(body[start : start+4]) {
				case "DST ":
					info.Codec = "dst"
				default:
					info.Codec = "dsd_msbf"
				}
			}
		}
		step := 12 + size
		if size%2 == 1 {
			step++
		}
		pos += step
	}
}

func dffTextValue(body []byte) string {
	if len(body) < 4 {
		return ""
	}
	n := intFromUint64(uint64(binary.BigEndian.Uint32(body[:4])))
	if n <= 0 || n > len(body)-4 {
		return ""
	}
	return strings.TrimSpace(strings.TrimRight(string(body[4:4+n]), "\x00"))
}

// parseDFFDIIN 解析 DIIN 容器里的 DITI/DIAR 文本块。
// hanxi/tag 的 DFF 写入只会更新这两个字段，读取侧必须能回读。
func parseDFFDIIN(body []byte, info *AudioInfo) {
	pos := 0
	for pos+12 <= len(body) {
		id := string(body[pos : pos+4])
		rawSize := binary.BigEndian.Uint64(body[pos+4 : pos+12])
		size := intFromUint64(rawSize)
		if size > len(body)-pos-12 {
			return
		}
		value := dffTextValue(body[pos+12 : pos+12+size])
		switch id {
		case "DITI":
			if info.Title == "" {
				info.Title = value
			}
		case "DIAR":
			if info.Artist == "" {
				info.Artist = value
			}
		}
		step := 12 + size
		if size%2 == 1 {
			step++
		}
		pos += step
	}
}

// ReadDFF 读取 Philips DSDIFF（.dff）。PROP/SND 提供采样率与声道，DSD/DST 块提供时长。
func ReadDFF(path string) (*AudioInfo, error) {
	f, err := os.Open(path) // #nosec G304 -- path 为已入库音频文件，API 层入口已做音乐根目录校验
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	head := make([]byte, 16)
	if _, err := io.ReadFull(f, head); err != nil || string(head[:4]) != "FRM8" || string(head[12:16]) != "DSD " {
		return nil, errors.New("不是有效的 DFF 文件")
	}
	info := &AudioInfo{
		Path:    path,
		Format:  "dff",
		Codec:   "dsd_msbf",
		Bits:    1,
		Size:    st.Size(),
		MTime:   st.ModTime().Unix(),
		Mp3Text: map[string]string{},
	}
	var audioBytes int64
	off := int64(16)
	for off+12 <= st.Size() {
		if _, err := f.Seek(off, io.SeekStart); err != nil {
			break
		}
		ch := make([]byte, 12)
		if _, err := io.ReadFull(f, ch); err != nil {
			break
		}
		id := string(ch[:4])
		rawSize := binary.BigEndian.Uint64(ch[4:12])
		remaining := st.Size() - off - 12
		if remaining < 0 || rawSize > uint64(remaining) {
			break
		}
		size := int64FromUint64(rawSize)
		bodyAt := off + 12
		switch id {
		case "PROP":
			n := size
			if n > 1<<20 {
				n = 1 << 20
			}
			body := make([]byte, n)
			if _, err := f.Seek(bodyAt, io.SeekStart); err == nil {
				if _, err := io.ReadFull(f, body); err == nil {
					parseDFFProp(body, info)
				}
			}
		case "DSD ", "DST ":
			if size > audioBytes {
				audioBytes = size
			}
			if id == "DST " {
				info.Codec = "dst"
			}
		case "ID3 ":
			n := size
			if n > id3MaxRead {
				n = id3MaxRead
			}
			body := make([]byte, n)
			if _, err := f.Seek(bodyAt, io.SeekStart); err == nil {
				if _, err := io.ReadFull(f, body); err == nil {
					parseID3Tag(body, info)
				}
			}
		case "DIIN":
			n := size
			if n > 1<<20 {
				n = 1 << 20
			}
			body := make([]byte, n)
			if _, err := f.Seek(bodyAt, io.SeekStart); err == nil {
				if _, err := io.ReadFull(f, body); err == nil {
					parseDFFDIIN(body, info)
				}
			}
		}
		step := 12 + size
		if size%2 == 1 {
			step++
		}
		off += step
	}
	if audioBytes > 0 && info.Rate > 0 && info.Channels > 0 && info.Codec != "dst" {
		info.Duration = float64(audioBytes*8) / float64(info.Channels*info.Rate)
	}
	return info, nil
}
