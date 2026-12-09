package media

// WAV / APE 读取：标签由 hanxi/tag 解析，技术参数从 Metadata.Raw 取。
// WAV 的 RIFF INFO / ID3 chunk、APE 的 APEv2 都由库统一处理，避免再写一套容器解析。

import (
	"os"
	"sort"
	"strconv"
	"strings"

	mltag "github.com/hanxi/tag"
)

func rawInt(raw map[string]interface{}, key string) int {
	for k, v := range raw {
		if !strings.EqualFold(k, key) {
			continue
		}
		switch n := v.(type) {
		case int:
			return n
		case int8:
			return int(n)
		case int16:
			return int(n)
		case int32:
			return int(n)
		case int64:
			return int(n)
		case uint:
			return int(n)
		case uint8:
			return int(n)
		case uint16:
			return int(n)
		case uint32:
			return int(n)
		case uint64:
			return intFromUint64(n)
		case float64:
			return int(n)
		case float32:
			return int(n)
		}
	}
	return 0
}

func readLibraryAudio(path, format, codec string) (*AudioInfo, error) {
	f, err := os.Open(path) // #nosec G304 -- path 为已入库音频文件，API 层入口已做音乐根目录校验
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	meta, err := mltag.ReadFrom(f)
	if err != nil {
		return nil, err
	}
	raw := meta.Raw()
	info := &AudioInfo{
		Path:        path,
		Format:      format,
		Codec:       codec,
		Title:       meta.Title(),
		Artist:      meta.Artist(),
		AlbumArtist: meta.AlbumArtist(),
		Album:       meta.Album(),
		Duration:    meta.Duration().Seconds(),
		Rate:        meta.SampleRate(),
		Bits:        rawInt(raw, "bits_per_sample"),
		Channels:    rawInt(raw, "channels"),
		Size:        st.Size(),
		MTime:       st.ModTime().Unix(),
	}
	if n, total := meta.Track(); n > 0 {
		// 保留「7/12」这种总轨数，页面和整理模板能看出专辑规模；
		// 各处解析（normalizeTrack / normTrackNo）本来就只取斜杠前一段。
		if total > 0 {
			info.Track = strconv.Itoa(n) + "/" + strconv.Itoa(total)
		} else {
			info.Track = strconv.Itoa(n)
		}
	}
	if info.Rate == 0 {
		info.Rate = rawInt(raw, "sample_rate")
	}
	if pic := meta.Picture(); pic != nil {
		info.Cover = pic.Data
	}
	for k, v := range raw {
		switch strings.ToLower(k) {
		case "sample_rate", "bits_per_sample", "channels", "data_size":
			continue
		}
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			info.Comments = append(info.Comments, Comment{Key: k, Value: s})
		}
	}
	if s := strings.TrimSpace(meta.Comment()); s != "" {
		info.Comments = append(info.Comments, Comment{Key: "comment", Value: s})
	}
	hasLyric := false
	for _, c := range info.Comments {
		if IsLyricField(c.Key) && strings.TrimSpace(c.Value) != "" {
			hasLyric = true
			info.Lyrics = append(info.Lyrics, InlineLyric{Key: c.Key, Text: c.Value})
		}
	}
	if s := strings.TrimSpace(meta.Lyrics()); s != "" && !hasLyric {
		info.Lyrics = append(info.Lyrics, InlineLyric{Key: "lyrics", Text: s})
	}
	sort.Slice(info.Lyrics, func(i, j int) bool {
		return lyricRank(info.Lyrics[i].Key) < lyricRank(info.Lyrics[j].Key)
	})
	return info, nil
}

func ReadWAV(path string) (*AudioInfo, error) {
	return readLibraryAudio(path, "wav", "pcm")
}

func ReadAPE(path string) (*AudioInfo, error) {
	return readLibraryAudio(path, "ape", "ape")
}
