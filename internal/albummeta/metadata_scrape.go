package albummeta

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/match"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

// ScrapeAudioTagsFor 只在“同时改音频标签”开启时执行：用平台专辑元数据写 album/artist，
// 并尽量把平台封面或专辑目录封面写进 FLAC/MP3。歌词不做任何替换。
func albumCoverBytes(cfg Obj, meta Obj, dir string) []byte {
	if u := core.Str(meta["cover_url"]); u != "" {
		if b := provider.FetchCoverImage(cfg, u); len(b) > 0 {
			return b
		}
	}
	if u := provider.PlatformAlbumCoverURL(cfg, meta); u != "" {
		if b := provider.FetchCoverImage(cfg, u); len(b) > 0 {
			return b
		}
	}
	if dir != "" {
		if p := scan.FindCover(dir, true); p != "" {
			if b, err := os.ReadFile(p); err == nil && len(b) > 0 && len(b) <= media.CoverEmbedMax { // #nosec G304 -- p 由 FindCover 在已授权专辑目录内枚举得到
				return b
			}
		}
	}
	return nil
}

// coverAlreadyPresent 判断音频文件里是否已有与目标内容等价的内嵌封面。
// 用于封面写入幂等：已有一致封面时跳过写盘，避免 staging+rename 刷新 mtime
// 而被实时监控再次捕获，形成"刮削→改mtime→重扫→再刮削"的自激循环。
//
// 比较在归一化后进行：写入路径会对 GIF/WebP 等转成 JPEG，读出的字节与原始
// 目标可能不同；两边都过 NormalizeCoverForEmbedding 才能稳定判定等价。
// 无法读取/解码的封面一律返回 false（保守：宁可重写一次，也不误判为已存在）。
func coverAlreadyPresent(audioPath string, wantCover []byte) bool {
	if len(wantCover) == 0 || audioPath == "" {
		return false
	}
	want, _, err := media.NormalizeCoverForEmbedding(wantCover)
	if err != nil || len(want) == 0 {
		return false
	}
	info, err := media.ReadAudio(audioPath)
	if err != nil || info == nil || len(info.Cover) == 0 {
		return false
	}
	have, _, err := media.NormalizeCoverForEmbedding(info.Cover)
	if err != nil || len(have) == 0 {
		return false
	}
	return bytes.Equal(want, have)
}

func ScrapeAudioTagsFor(j ScrapeJob, cfg Obj, source []Obj, inScope func(Obj) bool,
	getRec func(string) Obj, dryRun bool) (tagged, covers, saveFailed int, cancelled bool) {
	return ScrapeAudioTagsRange(j, cfg, source, inScope, getRec, dryRun, 0, 100)
}

// ScrapeAudioTagsRange 与 ScrapeAudioTagsFor 相同，但把逐曲进度映射到
// [from, to] 这段百分比里。全自动任务的总进度是 0–100，标签阶段从 80 开始；
// 如果用曲目序号直接 Tick，进度会从 80 倒退甚至超过 100。
func ScrapeAudioTagsRange(j ScrapeJob, cfg Obj, source []Obj, inScope func(Obj) bool,
	getRec func(string) Obj, dryRun bool, from, to int) (tagged, covers, saveFailed int, cancelled bool) {
	metas := LoadAlbumMeta()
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
		if err := SaveTrackBatch(recs, bases); err != nil {
			saveFailed += len(pending)
			if j != nil {
				j.LogP("error", fmt.Sprintf("标签刮削：%d 首曲库保存失败：%s", len(pending), err.Error()), "tag_scrape_db_save_failed", core.Obj{"n": len(pending), "detail": err.Error()})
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
			pct := to
			if n := len(source); n > 0 {
				pct = from + (i*(to-from))/n
			}
			j.Tick(pct, "刮削标签 "+core.Str(t["name"]))
		}
		rec := t
		if getRec != nil {
			if r := getRec(core.Str(t["id"])); r != nil {
				rec = r
			}
		}
		base := core.CopyObj(rec)
		// 注意：lyricLocked（人工标记纯音乐/已处理）只保护歌词不被覆盖，
		// 标签刮削完全不碰歌词，不应因此跳过整首——否则标过记的曲目永远拿不到标签/封面。
		if b, _ := rec["tag_writable"].(bool); !b {
			continue
		}
		meta := match.AlbumMetaFor(metas, core.Str(rec["album_id"]))
		// 人工编辑并锁定的专辑，自动刮削不再覆盖标签/封面。
		if b, _ := meta["tag_locked"].(bool); b {
			continue
		}
		albumName := strings.TrimSpace(core.Str(meta["name"]))
		artist := strings.TrimSpace(core.Str(meta["artist"]))
		if albumName == "" && artist == "" {
			continue
		}
		aid := core.Str(rec["album_id"])
		var cover []byte
		if !coverDone[aid] {
			cover = albumCoverBytes(cfg, meta, core.Str(rec["album_dir"]))
			coverMemo[aid] = cover
			coverDone[aid] = true
		} else {
			cover = coverMemo[aid]
		}
		updates := map[string]string{}
		if albumName != "" && core.Str(rec["album_name"]) != albumName {
			updates["album"] = albumName
		}
		// 专辑艺人只能写 albumartist，绝不能覆盖曲目级 artist：
		// 以前这里写 updates["artist"]，多艺人专辑/合集里每首曲目的
		// 「A feat. B / 群星 - 某某」会被统一改成专辑艺人，写盘还是无备份的
		// staging 替换；随后按 tag_artist 重命名，文件名也一起被污染。
		if artist != "" && core.Str(rec["album_artist_tag"]) != artist {
			updates["albumartist"] = artist
		}
		if core.Str(rec["title"]) == "" {
			// 不能直接拿整段文件名当标题：stem 里通常还带「01 - 」和歌手名，
			// 写进去就是脏标题，之后重命名还会把这个脏值带到路径上。
			// 复用扫描同一套去前缀/去歌手逻辑。
			name := core.Str(rec["name"])
			stem := strings.TrimSuffix(name, filepath.Ext(name))
			if stem != "" {
				if t := scan.TitleFromStem(stem, core.Str(rec["tag_artist"]), core.Str(rec["artist"])); t != "" {
					updates["title"] = t
				}
			}
		}
		// 封面幂等：标签已经一致、只剩封面时，若音频里已有内容等价的封面就跳过
		// 写入。WriteAudioTagsWithCover 走 staging + rename，即使内容完全相同也会
		// 刷新音频 mtime；在开启实时监控的机器上，这会形成
		// "刮削写封面 → mtime 变 → fsnotify → 增量扫描 → 再刮削" 的自激循环，
		// 表现为 app 无人操作却反复触发"自动刮削（实时监控 N 首）"并刷 webhook。
		if len(updates) == 0 && len(cover) > 0 && coverAlreadyPresent(core.Str(rec["path"]), cover) {
			continue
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
				j.LogP("info", core.Str(rec["name"])+"：预检可写标签/封面", "tag_scrape_precheck", core.Obj{"name": core.Str(rec["name"])})
			}
			continue
		}
		// 标签写入本身是 staging + 校验 + rename（失败时原文件不受影响），
		// 不再额外做备份。
		if err := media.WriteAudioTagsWithCover(core.Str(rec["path"]), updates, cover, nil, false); err != nil {
			if j != nil {
				j.LogP("warn", fmt.Sprintf("%s · 写标签/封面失败：%s", core.Str(rec["name"]), err.Error()), "tag_scrape_write_failed", core.Obj{"name": core.Str(rec["name"]), "detail": err.Error()})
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
				j.Logf("info", core.Str(rec["name"])+"："+strings.Join(parts, "；"))
			}
		}
		fresh := RecheckTrack(rec, core.Str(rec["lrc_path"]), cfg)
		fresh["edited_at"] = time.Now().Unix()
		ApplyManual(fresh, ManualOf(rec), nil)
		pending = append(pending, pendingMetaSave{rec: fresh, base: base, tagged: len(updates) > 0, cover: len(cover) > 0})
	}
	return
}
