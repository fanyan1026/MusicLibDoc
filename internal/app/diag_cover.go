package app

// 封面诊断文本报告：统计 album_dir / 新老封面字段覆盖率，按专辑抽样三个封面来源。

import (
	"fmt"
	"io"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/coverlib"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// WriteDiagCoverReport 输出封面管线诊断纯文本。
func (s *DiagService) WriteDiagCoverReport(w io.Writer) {
	tracks := diagCoverTracks()
	fmt.Fprintf(w, "tracks total: %d\n", len(tracks))
	diagCoverCounts(w, tracks)
	byAlbum := diagCoverGroup(tracks)
	fmt.Fprintf(w, "unique albums: %d\n\n", len(byAlbum))
	diagCoverSamples(w, byAlbum, 15)
}

func diagCoverTracks() []model.Track {
	var tracks []model.Track
	store.DbRead(func(lib *model.Library) {
		for _, t := range lib.Tracks {
			tracks = append(tracks, t)
		}
	})
	return tracks
}

// diagCoverCounts 统计 album_dir / 新老封存字段的覆盖率，定位「字段整批丢失」。
func diagCoverCounts(w io.Writer, tracks []model.Track) {
	var noDir, hasDir, hasEmbeddedPath, hasOldEmbedded int
	for _, t := range tracks {
		if t.AlbumDir != "" {
			hasDir++
		} else {
			noDir++
		}
		if t.CoverEmbeddedPath != "" {
			hasEmbeddedPath++
		}
		if v := t.CoverEmbedded; v != nil {
			switch v.(type) {
			case string, []byte, []interface{}:
				hasOldEmbedded++
			}
		}
	}
	fmt.Fprintf(w, "with album_dir: %d  (empty: %d)\n", hasDir, noDir)
	fmt.Fprintf(w, "with cover_embedded_path: %d\n", hasEmbeddedPath)
	fmt.Fprintf(w, "with old cover_embedded: %d\n", hasOldEmbedded)
}

func diagCoverGroup(tracks []model.Track) map[string][]model.Track {
	byAlbum := map[string][]model.Track{}
	for _, t := range tracks {
		if aid := t.AlbumID; aid != "" {
			byAlbum[aid] = append(byAlbum[aid], t)
		}
	}
	return byAlbum
}

// diagCoverSamples 按专辑抽样打印三个封面的来源，limit 控制条数避免刷爆终端。
func diagCoverSamples(w io.Writer, byAlbum map[string][]model.Track, limit int) {
	n := 0
	for aid, ts := range byAlbum {
		if n >= limit {
			break
		}
		diagCoverOne(w, aid, ts)
		n++
	}
}

func diagCoverOne(w io.Writer, aid string, ts []model.Track) {
	first := ts[0]
	dir := first.AlbumDir
	single := diagCoverIsSingle(first, ts)
	top := !single
	var findCv, embCv, finalCv string
	if dir == "" {
		findCv = "(album_dir empty)"
	} else if findCv = coverlib.FindCover(dir, top); findCv == "" {
		findCv = "(not found)"
	}
	if embCv = coverlib.CoverFromEmbedded(ts); embCv == "" {
		embCv = "(not found)"
	}
	if finalCv = coverlib.CoverURL(aid, dir, top, ts); finalCv == "" {
		finalCv = "(EMPTY — 这就是问题！)"
	}
	// ID 通常是 hash，但诊断接口要对任何数据都安全：短 ID/非 ASCII 时
	// 直接切片会 panic 或切出半个 UTF-8 字符，用 rune 安全截断。
	shortID := aid
	if rs := []rune(aid); len(rs) > 8 {
		shortID = string(rs[:8])
	}
	fmt.Fprintf(w, "ALBUM %s  single=%v top=%v\n", shortID, single, top)
	fmt.Fprintf(w, "  dir      = %s\n", dir)
	fmt.Fprintf(w, "  scan.FindCover= %s\n", findCv)
	fmt.Fprintf(w, "  embedded = %s\n", embCv)
	fmt.Fprintf(w, "  FINAL    = %s\n\n", finalCv)
}

// diagCoverIsSingle 判断专辑是否按单曲处理：单曲、或只有一条且没有专辑艺人标签。
func diagCoverIsSingle(first model.Track, ts []model.Track) bool {
	if first.IsSingle {
		return true
	}
	return len(ts) == 1 && strings.TrimSpace(first.AlbumArtistTag) == ""
}
