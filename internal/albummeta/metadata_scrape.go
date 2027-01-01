package albummeta

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/coverlib"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/naming"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// albumCoverBytes 取用于写入音频的封面：优先平台封面，其次专辑目录封面。
func albumCoverBytes(cfg *provider.Runtime, meta model.Album, dir string) []byte {
	if u := core.Str(meta.Extra["cover_url"]); u != "" {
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
		if p := coverlib.FindCover(dir, true); p != "" {
			if b, err := core.ReadFileLimit(p, media.CoverEmbedMax); err == nil && len(b) > 0 { // #nosec G304 -- p 由 FindCover 在已授权专辑目录内枚举得到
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

// tagPending 是一首已写完标签、待整批保存的曲目记录。
type tagPending struct {
	rec           model.Track
	base          model.Track
	tagged, cover bool
}

// tagScrape 是一次标签刮削的执行状态：专辑元数据、封面缓存与待保存批次。
type tagScrape struct {
	j        ScrapeJob
	cfg      *provider.Runtime
	lyricCfg model.LyricConfig
	source   []model.Track
	inScope  func(model.Track) bool
	getRec   func(string) (model.Track, bool)
	dryRun   bool
	from     int
	to       int

	metas     map[string]model.Album
	coverMemo map[string][]byte
	coverDone map[string]bool
	pending   []tagPending

	tagged, covers, saveFailed int
	cancelled                  bool
}

// ScrapeAudioTagsRange 与 ScrapeAudioTagsFor 相同，但把逐曲进度映射到
// [from, to] 这段百分比里。全自动任务的总进度是 0–100，标签阶段从 80 开始；
// 如果用曲目序号直接 Tick，进度会从 80 倒退甚至超过 100。
func ScrapeAudioTagsRange(j ScrapeJob, cfg *provider.Runtime, lyricCfg model.LyricConfig, source []model.Track, inScope func(model.Track) bool,
	getRec func(string) (model.Track, bool), dryRun bool, from, to int) (tagged, covers, saveFailed int, cancelled bool) {
	s := &tagScrape{
		j: j, cfg: cfg, lyricCfg: lyricCfg, source: source, inScope: inScope, getRec: getRec,
		dryRun: dryRun, from: from, to: to,
		metas:     LoadAlbumMeta(),
		coverMemo: map[string][]byte{},
		coverDone: map[string]bool{},
	}
	// 标签刮削同样按批落盘：每首 saveTrack 都会重写整个 tracks.json。
	// 文件已经写完但批量保存失败时，不能把这首计入 tagged/covers。
	// 这里必须显式 flush 再返回：用 defer 的话返回值在 flush 之前就被求值，
	// 整批写成功的 tagged/covers 会全部变 0（且调用方以为一首都没刮到）。
	s.loop()
	s.flush()
	return s.tagged, s.covers, s.saveFailed, s.cancelled
}

// loop 逐曲推进：范围过滤 → 取消 → 进度 → 取最新记录 → 可写判定 → 规划 →
// 预检或写入 → 入待存批次。
func (s *tagScrape) loop() {
	for i, t := range s.source {
		if !s.inScope(t) {
			continue
		}
		if s.j != nil && s.j.Cancelled() {
			s.cancelled = true
			return
		}
		s.tick(i, t)
		rec := s.latest(t)
		base := rec.Clone()
		// 注意：lyricLocked（人工标记纯音乐/已处理）只保护歌词不被覆盖，
		// 标签刮削完全不碰歌词，不应因此跳过整首——否则标过记的曲目永远拿不到标签/封面。
		if !rec.TagWritable {
			continue
		}
		meta := s.metas[rec.AlbumID]
		// 人工编辑并锁定的专辑，自动刮削不再覆盖标签/封面。
		if meta.TagLocked {
			continue
		}
		updates, cover, ok := s.plan(rec, meta)
		if !ok {
			continue
		}
		if s.dryRun {
			s.precheck(rec, updates, cover)
			continue
		}
		if !s.write(rec, updates, cover) {
			continue
		}
		s.queue(rec, base, updates, cover)
	}
}

func (s *tagScrape) tick(i int, t model.Track) {
	if s.j == nil {
		return
	}
	pct := s.to
	if n := len(s.source); n > 0 {
		pct = s.from + (i*(s.to-s.from))/n
	}
	s.j.Tick(pct, "刮削标签 "+t.Name)
}

// latest 取该曲目的最新记录（调用方给了 getRec 时以库里的为准）。
func (s *tagScrape) latest(t model.Track) model.Track {
	if s.getRec == nil {
		return t
	}
	if r, ok := s.getRec(t.ID); ok {
		return r
	}
	return t
}

// plan 决定要写哪些字段与封面。返回 false 表示这首无需改动。
func (s *tagScrape) plan(rec model.Track, meta model.Album) (map[string]string, []byte, bool) {
	albumName := strings.TrimSpace(meta.Name)
	artist := strings.TrimSpace(meta.Artist)
	if albumName == "" && artist == "" {
		return nil, nil, false
	}
	cover := s.coverFor(rec, meta)
	updates := map[string]string{}
	if albumName != "" && rec.AlbumName != albumName {
		updates["album"] = albumName
	}
	// 专辑艺人只能写 albumartist，绝不能覆盖曲目级 artist：
	// 以前这里写 updates["artist"]，多艺人专辑/合集里每首曲目的
	// 「A feat. B / 群星 - 某某」会被统一改成专辑艺人，写盘还是无备份的
	// staging 替换；随后按 tag_artist 重命名，文件名也一起被污染。
	if artist != "" && rec.AlbumArtistTag != artist {
		updates["albumartist"] = artist
	}
	if rec.Title == "" {
		// 不能直接拿整段文件名当标题：stem 里通常还带「01 - 」和歌手名，
		// 写进去就是脏标题，之后重命名还会把这个脏值带到路径上。
		// 复用扫描同一套去前缀/去歌手逻辑。
		stem := strings.TrimSuffix(rec.Name, filepath.Ext(rec.Name))
		if stem != "" {
			if t := naming.TitleFromStem(stem, rec.TagArtist, rec.Artist); t != "" {
				updates["title"] = t
			}
		}
	}
	// 封面幂等：标签已经一致、只剩封面时，若音频里已有内容等价的封面就跳过
	// 写入。WriteAudioTagsWithCover 走 staging + rename，即使内容完全相同也会
	// 刷新音频 mtime；在开启实时监控的机器上，这会形成
	// "刮削写封面 → mtime 变 → fsnotify → 增量扫描 → 再刮削" 的自激循环，
	// 表现为 app 无人操作却反复触发"自动刮削（实时监控 N 首）"并刷 webhook。
	if len(updates) == 0 && len(cover) > 0 && coverAlreadyPresent(rec.Path, cover) {
		return nil, nil, false
	}
	if len(updates) == 0 && len(cover) == 0 {
		return nil, nil, false
	}
	return updates, cover, true
}

// coverFor 按专辑缓存封面字节：同一张专辑只取一次网络/目录封面。
func (s *tagScrape) coverFor(rec model.Track, meta model.Album) []byte {
	aid := rec.AlbumID
	if s.coverDone[aid] {
		return s.coverMemo[aid]
	}
	cover := albumCoverBytes(s.cfg, meta, rec.AlbumDir)
	s.coverMemo[aid] = cover
	s.coverDone[aid] = true
	return cover
}

// precheck 预检模式：只计数与记日志，不写盘。
func (s *tagScrape) precheck(rec model.Track, updates map[string]string, cover []byte) {
	if len(updates) > 0 {
		s.tagged++
	}
	if len(cover) > 0 {
		s.covers++
	}
	if s.j != nil {
		s.j.LogP("info", rec.Name+"：预检可写标签/封面", "tag_scrape_precheck", model.NoteParams{"name": rec.Name})
	}
}

func tagScrapePathError(path string) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("音频路径为空")
	}
	if !store.LoadRootPolicy().CheckLoose(path).Allow {
		return fmt.Errorf("曲目路径不在音乐目录内")
	}
	return nil
}

// write 真正写标签+封面并打日志。写失败只 warn 并跳过这首。
// 标签写入本身是 staging + 校验 + rename（失败时原文件不受影响），不再额外做备份。
func (s *tagScrape) write(rec model.Track, updates map[string]string, cover []byte) bool {
	if err := tagScrapePathError(rec.Path); err != nil {
		if s.j != nil {
			s.j.LogP("warn", fmt.Sprintf("%s · 写标签/封面失败：%s", rec.Name, err.Error()), "tag_scrape_write_failed", model.NoteParams{"name": rec.Name, "detail": err.Error()})
		}
		return false
	}
	if err := media.WriteAudioTagsWithCover(rec.Path, updates, cover, nil, false); err != nil {
		if s.j != nil {
			s.j.LogP("warn", fmt.Sprintf("%s · 写标签/封面失败：%s", rec.Name, err.Error()), "tag_scrape_write_failed", model.NoteParams{"name": rec.Name, "detail": err.Error()})
		}
		return false
	}
	if (len(updates) > 0 || len(cover) > 0) && s.j != nil {
		parts := []string{}
		for k, v := range updates {
			parts = append(parts, k+" → "+v)
		}
		if len(cover) > 0 {
			parts = append(parts, fmt.Sprintf("封面 %d KB", len(cover)/1024))
		}
		s.j.Logf("INFO", rec.Name+"："+strings.Join(parts, "；"))
	}
	// 标签/封面写盘成功后同步刷新入库账本的目标指纹与内容哈希，撤销时
	// 不会因大小变化或内容更新被误判为换歌；账本不可用不影响写标签结果。
	if led, lerr := intake.Default(); lerr == nil {
		if _, terr := led.TouchDstFile(rec.Path); terr != nil && s.j != nil {
			s.j.Logf("WARN", fmt.Sprintf("%s · 刷新入库账本指纹失败：%s", rec.Name, terr.Error()))
		}
	}
	return true
}

// queue 复检后收进待保存批次。
func (s *tagScrape) queue(rec, base model.Track, updates map[string]string, cover []byte) {
	fresh := recheckTrack(rec, rec.LrcPath, s.lyricCfg)
	fresh.SetEditedAt(time.Now().UnixNano())
	applyManual(&fresh, manualOf(rec), nil)
	s.pending = append(s.pending, tagPending{rec: fresh, base: base, tagged: len(updates) > 0, cover: len(cover) > 0})
}

// flush 整批保存；失败时这批全部计入 saveFailed，成功才累加 tagged/covers。
func (s *tagScrape) flush() {
	if len(s.pending) == 0 {
		return
	}
	recs := make([]model.Track, 0, len(s.pending))
	bases := make([]model.Track, 0, len(s.pending))
	for _, p := range s.pending {
		recs = append(recs, p.rec)
		bases = append(bases, p.base)
	}
	if err := saveTrackBatch(recs, bases); err != nil {
		s.saveFailed += len(s.pending)
		if s.j != nil {
			s.j.LogP("error", fmt.Sprintf("标签刮削：%d 首曲库保存失败：%s", len(s.pending), err.Error()), "tag_scrape_db_save_failed",
				model.NoteParams{"n": len(s.pending), "detail": err.Error()})
		}
	} else {
		for _, p := range s.pending {
			if p.tagged {
				s.tagged++
			}
			if p.cover {
				s.covers++
			}
		}
	}
	s.pending = nil
}
