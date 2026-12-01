package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const coverEmbedMax = 12 << 20

// scrapeAudioTagsFor 只在“同时改音频标签”开启时执行：用平台专辑元数据写 album/artist，
// 并尽量把平台封面或专辑目录封面写进 FLAC/MP3。歌词不做任何替换。
func albumCoverBytes(cfg Obj, meta Obj, dir string) []byte {
	if u := str(meta["cover_url"]); u != "" {
		if b := fetchCoverImage(cfg, u); len(b) > 0 {
			return b
		}
	}
	if u := platformAlbumCoverURL(cfg, meta); u != "" {
		if b := fetchCoverImage(cfg, u); len(b) > 0 {
			return b
		}
	}
	if dir != "" {
		if p := findCover(dir, true); p != "" {
			if b, err := os.ReadFile(p); err == nil && len(b) > 0 && len(b) <= coverEmbedMax {
				return b
			}
		}
	}
	return nil
}

func scrapeAudioTagsFor(j *Job, cfg Obj, source []Obj, inScope func(Obj) bool,
	getRec func(string) Obj, dryRun bool, backupDir string) (tagged, covers, saveFailed int, cancelled bool) {
	metas := loadAlbumMeta()
	coverMemo := map[string][]byte{}
	coverDone := map[string]bool{}
	// 标签刮削同样按批落盘：每首 saveTrack 都会重写整个 tracks.json。
	// 文件已经写完但批量保存失败时，不能把这首计入 tagged/covers。
	type pendingMetaSave struct {
		rec           Obj
		base          Obj
		tagged, cover bool
	}
	pending := []pendingMetaSave{}
	flush := func() {
		if len(pending) == 0 {
			return
		}
		recs := make([]Obj, 0, len(pending))
		bases := make([]Obj, 0, len(pending))
		for _, p := range pending {
			recs = append(recs, p.rec)
			bases = append(bases, p.base)
		}
		if err := saveTrackBatch(recs, bases); err != nil {
			saveFailed += len(pending)
			if j != nil {
				j.Logf("error", fmt.Sprintf("标签刮削：%d 首曲库保存失败：%s", len(pending), err.Error()))
			}
		} else {
			for _, p := range pending {
				if p.tagged {
					tagged++
				}
				if p.cover {
					covers++
				}
			}
		}
		pending = nil
	}
	defer flush()

	for i, t := range source {
		if !inScope(t) {
			continue
		}
		if j != nil && j.Cancelled() {
			cancelled = true
			return
		}
		if j != nil {
			j.Tick(i, "刮削标签 "+str(t["name"]))
		}
		rec := t
		if getRec != nil {
			if r := getRec(str(t["id"])); r != nil {
				rec = r
			}
		}
		base := copyObj(rec)
		// 注意：lyricLocked（人工标记纯音乐/已处理）只保护歌词不被覆盖，
		// 标签刮削完全不碰歌词，不应因此跳过整首——否则标过记的曲目永远拿不到标签/封面。
		if b, _ := rec["tag_writable"].(bool); !b {
			continue
		}
		meta := albumMetaFor(metas, str(rec["album_id"]))
		albumName := strings.TrimSpace(str(meta["name"]))
		artist := strings.TrimSpace(str(meta["artist"]))
		if albumName == "" && artist == "" {
			continue
		}
		aid := str(rec["album_id"])
		var cover []byte
		if !coverDone[aid] {
			cover = albumCoverBytes(cfg, meta, str(rec["album_dir"]))
			coverMemo[aid] = cover
			coverDone[aid] = true
		} else {
			cover = coverMemo[aid]
		}
		updates := map[string]string{}
		if albumName != "" && str(rec["album_name"]) != albumName {
			updates["album"] = albumName
		}
		if artist != "" && str(rec["artist"]) != artist {
			updates["artist"] = artist
		}
		if str(rec["title"]) == "" {
			stem := strings.TrimSuffix(str(rec["name"]), filepath.Ext(str(rec["name"])))
			if stem != "" {
				updates["title"] = stem
			}
		}
		if len(updates) == 0 && len(cover) == 0 {
			continue
		}
		if dryRun {
			if len(updates) > 0 {
				tagged++
			}
			if len(cover) > 0 {
				covers++
			}
			if j != nil {
				j.Logf("info", str(rec["name"])+"：预检可写标签/封面")
			}
			continue
		}
		// 备份失败必须中止写入：此时若继续覆盖标签/封面，用户以为有备份却无法回滚。
		if _, err := backupFile(str(rec["path"]), backupDir); err != nil {
			if j != nil {
				j.Logf("warn", str(rec["name"])+" · 备份失败，跳过写入："+err.Error())
			}
			continue
		}
		if err := writeAudioTagsWithCover(str(rec["path"]), updates, cover, nil, false); err != nil {
			if j != nil {
				j.Logf("warn", fmt.Sprintf("%s · 写标签/封面失败：%s", str(rec["name"]), err.Error()))
			}
			continue
		}
		if len(updates) > 0 || len(cover) > 0 {
			if j != nil {
				parts := []string{}
				for k, v := range updates {
					parts = append(parts, k+" → "+v)
				}
				if len(cover) > 0 {
					parts = append(parts, fmt.Sprintf("封面 %d KB", len(cover)/1024))
				}
				j.Logf("info", str(rec["name"])+"："+strings.Join(parts, "；"))
			}
		}
		fresh := recheckTrack(rec, str(rec["lrc_path"]), cfg)
		applyManual(fresh, manualOf(rec), nil)
		pending = append(pending, pendingMetaSave{rec: fresh, base: base, tagged: len(updates) > 0, cover: len(cover) > 0})
	}
	return
}
