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
			j.Tick(i, "刮削标签 "+core.Str(t["name"]))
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
		if artist != "" && core.Str(rec["artist"]) != artist {
			updates["artist"] = artist
		}
		if core.Str(rec["title"]) == "" {
			stem := strings.TrimSuffix(core.Str(rec["name"]), filepath.Ext(core.Str(rec["name"])))
			if stem != "" {
				updates["title"] = stem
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
				j.Logf("info", core.Str(rec["name"])+"：预检可写标签/封面")
			}
			continue
		}
		// 标签写入本身是 staging + 校验 + rename（失败时原文件不受影响），
		// 不再额外做备份。
		if err := media.WriteAudioTagsWithCover(core.Str(rec["path"]), updates, cover, nil, false); err != nil {
			if j != nil {
				j.Logf("warn", fmt.Sprintf("%s · 写标签/封面失败：%s", core.Str(rec["name"]), err.Error()))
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
