package app

// 曲目批量标签/封面的写用例：选目标、写盘（经 app.TagEdit* 原语）、
// 重算专辑分组、保存索引并迁移专辑元数据。HTTP 层只做请求解码、租约适配和响应编码。
// 写盘仍由 tagEditOne/media 文件事务完成，索引保存仍走 TrackRepository.SaveTracks。

import (
	"path/filepath"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/artistmeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// TracksTagsEditCommand 是一次已验证的批量标签编辑命令。
// Alive 在逐首写盘前检查租约/取消；LeaseValid 在落盘前与写盘后检查租约。
type TracksTagsEditCommand struct {
	Request    TagEditRequest
	Alive      func() bool
	LeaseValid func() bool
}

// TracksTagsEditOutcome 是批量标签编辑的完整结果。Partial 表示音频已写盘，
// 但租约失效或取消导致索引未保存，调用方应返回部分完成而不是整体失败。
type TracksTagsEditOutcome struct {
	Result  TagEditResult
	Partial bool
	Aborted string
}

// EditTracksTags 执行批量标签编辑用例。选中目标、写盘、重算 album_id、
// 保存索引与迁移专辑元数据都在这里完成；封面 pin 覆盖到索引保存之后才释放。
func (s *TracksService) EditTracksTags(cmd TracksTagsEditCommand) (TracksTagsEditOutcome, *TagEditFail) {
	req := cmd.Request
	repo := s.repo()
	targets, fail := selectTagEditTargetsOrErr(req, repo)
	if fail != nil {
		return TracksTagsEditOutcome{}, fail
	}
	if !req.DryRun && cmd.LeaseValid != nil && !cmd.LeaseValid() {
		return TracksTagsEditOutcome{}, &TagEditFail{Status: 409, Code: "manual_write_lease_expired", Msg: core.ManualWriteLeaseMsg}
	}
	res := runTagEdits(targets, req, cmd.Alive)
	defer res.ReleasePins()
	recs := res.Recs
	var albumUpdates albumRecomputeResult
	if !req.DryRun && (res.Canceled || (cmd.LeaseValid != nil && !cmd.LeaseValid())) {
		return TracksTagsEditOutcome{Result: res, Partial: true, Aborted: "manual_write_lease_expired"}, nil
	}
	if res.TagsChanged {
		albumUpdates = recomputeAlbumIDsForRecsWithPeers(collectTracksForRecompute(repo, recs), recs)
	}
	if !req.DryRun && len(recs) > 0 {
		saveRecs, saveBases := appendAlbumRecomputeExtras(recs, res.Bases, albumUpdates)
		if err := repo.SaveTracks(saveRecs, saveBases); err != nil {
			return TracksTagsEditOutcome{}, &TagEditFail{Status: 500, Code: "tags_saved_index_failed",
				Msg: "标签已写入，但曲库索引保存失败：" + err.Error(), Params: TagEditFailParams{Detail: err.Error()}}
		}
		// 匹配元数据跟着 album_id 迁移：新卡保留旧卡的平台映射/锁定状态，
		// 旧 id 已无曲目归属则一并清理，避免幽灵专辑。
		migrateAlbumMetaAfterReidWithRepo(repo, albumUpdates.Reid, req.AlbumName, res.ArtistChanged, saveRecs)
	}
	return TracksTagsEditOutcome{Result: res}, nil
}

// AlbumMetaEditCommand 是一次已验证的专辑元数据编辑命令。
type AlbumMetaEditCommand struct {
	Request    AlbumMetaEditRequest
	Options    AlbumMetaSaveOptions
	Alive      func() bool
	LeaseValid func() bool
}

// AlbumMetaEditOutcome 是专辑元数据编辑的结果；Partial 表示音频已写盘但租约
// 失效/取消导致索引与元数据未保存。
type AlbumMetaEditOutcome struct {
	Result  AlbumMetaEditResult
	Partial bool
	Aborted string
}

// EditAlbumMeta 执行专辑元数据编辑用例：写盘、租约判定、重算 album_id、
// 保存索引与专辑元数据，并在保存完成前保持封面 pin。
func (s *TracksService) EditAlbumMeta(cmd AlbumMetaEditCommand) (AlbumMetaEditOutcome, *TagEditFail) {
	req := cmd.Request
	if !req.DryRun && cmd.LeaseValid != nil && !cmd.LeaseValid() {
		return AlbumMetaEditOutcome{}, &TagEditFail{Status: 409, Code: "manual_write_lease_expired", Msg: core.ManualWriteLeaseMsg}
	}
	res := runAlbumMetaEdits(req, cmd.Alive)
	defer res.ReleasePins()
	if !req.DryRun {
		if res.Canceled || (cmd.LeaseValid != nil && !cmd.LeaseValid()) {
			return AlbumMetaEditOutcome{Result: res, Partial: true, Aborted: "manual_write_lease_expired"}, nil
		}
		if fail := s.SaveAlbumMetaEdit(req, res, cmd.Options); fail != nil {
			return AlbumMetaEditOutcome{}, fail
		}
	}
	return AlbumMetaEditOutcome{Result: res}, nil
}

// AlbumTracksForMetaEdit 读取指定 album_id 的曲目快照，供专辑编辑准备请求。
func (s *TracksService) AlbumTracksForMetaEdit(albumID string) []model.Track {
	var tracks []model.Track
	s.repo().Each(func(t model.Track) {
		if t.AlbumID == albumID {
			tracks = append(tracks, t)
		}
	})
	return tracks
}

// SaveAlbumMetaEdit 在专辑元数据编辑写盘后，按新分组重算 album_id，再保存索引与元数据。
func (s *TracksService) SaveAlbumMetaEdit(req AlbumMetaEditRequest, res AlbumMetaEditResult, opts AlbumMetaSaveOptions) *TagEditFail {
	var albumUpdates albumRecomputeResult
	if res.TagsChanged {
		albumUpdates = recomputeAlbumIDsForRecsWithPeers(collectTracksForRecompute(s.repo(), res.Recs), res.Recs)
	}
	saveRecs, saveBases := appendAlbumRecomputeExtras(res.Recs, res.Bases, albumUpdates)
	if err := s.repo().SaveTracks(saveRecs, saveBases); err != nil {
		return &TagEditFail{Status: 500, Code: "tags_saved_index_failed",
			Msg: "标签已写入，但曲库索引保存失败：" + err.Error(), Params: TagEditFailParams{Detail: err.Error()}}
	}
	if err := s.SaveAlbumMeta(req, res, opts); err != nil {
		return &TagEditFail{Status: 500, Code: "tags_saved_album_meta_failed",
			Msg: "标签已写入，但专辑元数据保存失败：" + err.Error(), Params: TagEditFailParams{Detail: err.Error()}}
	}
	return nil
}

// recomputeAlbumGroupsWithRepo 按扫描口径局部重算 recs 所属目录的专辑分组，
// 返回需要一起保存的同组曲目与 album_id 迁移关系。
func recomputeAlbumGroupsWithRepo(repo library.TrackRepository, recs []model.Track) albumRecomputeResult {
	return recomputeAlbumIDsForRecsWithPeers(collectTracksForRecompute(repo, recs), recs)
}

// albumDirInside 判断曲目专辑目录 ad 是否落在选中目录 dir 内（含自身与子目录）。
// 保持字面路径语义，按组件边界和目录身份判断，避免 /music/a 把 /music/ab 算进去。
func albumDirInside(ad, dir string) bool {
	switch store.RelateLexical(ad, dir) {
	case store.PathInside, store.PathSame:
		return true
	}
	return false
}

// tagEditTargetSelected 判断曲目是否属于本次批量标签编辑目标：若 idSet 非空，
// 只保留 id 命中的曲目；无论是否指定 id，每首仍必须落在 dir（含子目录）内。
func tagEditTargetSelected(t model.Track, dirNorm string, idSet map[string]bool) bool {
	if idSet != nil && !idSet[t.ID] {
		return false
	}
	// 与前端 buildDirTree/tracksInDir 同一套兜底：album_dir 为空的老曲目
	// 用 path 父目录归属目录，否则树里可见、列表和批量写永远选不中。
	ad := t.AlbumDir
	if ad == "" && t.Path != "" {
		ad = filepath.Dir(t.Path)
	}
	if ad == "" {
		return false
	}
	return albumDirInside(filepath.Clean(ad), dirNorm)
}

func selectTagEditTargets(all []model.Track, dirNorm string, idSet map[string]bool) []model.Track {
	var targets []model.Track
	for _, t := range all {
		if tagEditTargetSelected(t, dirNorm, idSet) {
			targets = append(targets, t)
		}
	}
	return targets
}

// selectTagEditTargetsOrErr 只认曲库里真实存在的目录，杜绝传任意路径写盘。
func selectTagEditTargetsOrErr(req TagEditRequest, repo library.TrackRepository) ([]model.Track, *TagEditFail) {
	dirNorm := filepath.Clean(req.Dir)
	var targets []model.Track
	repo.Each(func(t model.Track) {
		if tagEditTargetSelected(t, dirNorm, req.IDSet) {
			targets = append(targets, t.Clone())
		}
	})
	if len(targets) > 0 {
		return targets, nil
	}
	if req.IDSet != nil {
		return nil, &TagEditFail{Status: 404, Code: "directory_tracks_not_found", Msg: "所选曲目不在该目录下（或目录不在曲库中）"}
	}
	return nil, &TagEditFail{Status: 404, Code: "directory_empty", Msg: "该目录下没有曲目（或目录不在曲库中）"}
}

// trackAlbumDirClean 与 artistmeta.AlbumDirOf 同口径：优先 album_dir，空时退回 path 父目录。
func trackAlbumDirClean(t model.Track) string {
	ad := t.AlbumDir
	if ad == "" && t.Path != "" {
		ad = filepath.Dir(t.Path)
	}
	if ad == "" {
		return ""
	}
	return filepath.Clean(ad)
}

// collectTracksForRecompute 只收集本次重算涉及的目录下的曲目并转成视图副本。
// 以前每次改专辑名/标签都 ListTracks + TracksToObj 复制整库，十万首时单次保存
// 要分配整库对象；recomputeAlbumIDsForRecs 本身只按受影响目录分组，这里提前
// 用不克隆的 Each 过滤，分配量只跟当前专辑大小相关。
func collectTracksForRecompute(repo library.TrackRepository, recs []model.Track) []model.Track {
	dirs := map[string]bool{}
	for _, rec := range recs {
		if ad := artistmeta.AlbumDirOf(rec); ad != "" {
			dirs[ad] = true
		}
	}
	if len(dirs) == 0 {
		return nil
	}
	out := make([]model.Track, 0)
	repo.Each(func(t model.Track) {
		if dirs[trackAlbumDirClean(t)] {
			out = append(out, t.Clone())
		}
	})
	return out
}

// migrateAlbumMetaAfterReidWithRepo 在标签编辑重算 album_id 后，把匹配元数据迁到新 id。
// reid 是 旧 album_id → 裂出的新 album_id 集合（同一旧组可能裂成多个新组）。
// 迁移策略：
//   - 平台映射只留在一张卡上：旧 id 已无曲目时整体迁到新 id；否则按曲目数
//     决定归属——多数派保留完整元数据，拆出去的少数派只带 name/artist 走
//     自动匹配。同一 platform id / 封面 / manual 挂两张卡会让版本对比按
//     旧专辑拉列表，也让拆分卡显示原专辑封面；
//   - artistChanged 为真表示本次确实改了专辑艺人，此时把每个新组的 meta.artist
//     同步为重算后的组艺人——卡片文字优先取 meta.artist，不同步会出现「卡挂在
//     新歌手节点下、卡上却写旧歌手名」。只在真改时覆盖，避免把已匹配平台的
//     官方艺人名冲掉；
//   - 少数派不写 manual/state，自动匹配不会被永久跳过；
//   - 旧 id 已无曲目归属时删除其元数据，避免幽灵卡。
//
// 注意：旧元数据为空（这张专辑还没匹配过）时绝不凭空写 manual=true——
// 用户改个正确名字往往正是为了让它能匹配上，标了 manual 反而永远跳过。
// 失败只记日志不阻断响应——标签已写进文件，元数据可由用户重新确认。
func migrateAlbumMetaAfterReidWithRepo(repo library.TrackRepository, reid map[string]map[string]bool, albumName string, artistChanged bool, recs []model.Track) {
	if len(reid) == 0 {
		return
	}
	logf := store.Logf
	metas := albummeta.LoadAlbumMeta()
	remaining := map[string]int{}
	repo.Each(func(t model.Track) {
		remaining[t.AlbumID]++
	})
	display, displayArtist := map[string]string{}, map[string]string{}
	for _, rec := range recs {
		name := rec.AlbumName
		if name == "" {
			name = rec.Album
		}
		if name != "" {
			display[rec.AlbumID] = name
		}
		if rec.AlbumArtist != "" {
			displayArtist[rec.AlbumID] = rec.AlbumArtist
		}
	}
	for oldID, newIDs := range reid {
		oldMeta := model.Album{}
		if m, ok := metas[oldID]; ok {
			oldMeta = m.Clone()
		}
		oldN := remaining[oldID]
		mainNewID, mainN := "", -1
		for nid := range newIDs {
			if remaining[nid] > mainN || (remaining[nid] == mainN && nid < mainNewID) {
				mainNewID, mainN = nid, remaining[nid]
			}
		}
		// 旧 id 仍有曲目 → 这是一次拆分而非整体改名。平台映射只能留一边：
		// 新组曲目更多时迁到新组并清掉旧卡的平台字段；否则留在旧卡，新组
		// 只带 name/artist。拆分卡暂时没封面，自动匹配成功后恢复。
		// 曲目数相等时归新卡：用户改名的那张卡才该带封面/平台映射，
		// 否则 10 首拆成 5/5 会出现「新名卡没封面、旧名卡有封面」。
		// 改回原名时 new 组清零（oldN==0），映射会整份搬回去，不会来回搬。
		mappingOnNew := oldN == 0 || mainN >= oldN
		if mappingOnNew && oldN > 0 && albumMetaHasPlatform(oldMeta) {
			stripped := albumMetaWithoutPlatform(oldMeta)
			if !stripped.IsEmpty() {
				if err := albummeta.SaveAlbumMeta(oldID, stripped); err != nil {
					logf("WARN", "Failed to clean up the old album platform mapping "+oldID+"："+err.Error())
				}
			}
		}
		for nid := range newIDs {
			var meta model.Album
			if nid == mainNewID && mappingOnNew {
				meta = oldMeta.Clone()
			}
			name := display[nid]
			if name == "" {
				name = albumName
			}
			if name != "" {
				meta.Name = name
			}
			if artistChanged {
				if a := displayArtist[nid]; a != "" {
					meta.Artist = a
				}
			}
			// 只改专辑艺人（name 为空）且非主目标时 meta 会是空记录，落盘
			// 只会留下一条无意义的空元数据。
			if meta.IsEmpty() {
				continue
			}
			if err := albummeta.SaveAlbumMeta(nid, meta); err != nil {
				logf("WARN", "Failed to migrate album metadata to the new album_id "+nid+"："+err.Error())
				continue
			}
		}
		if oldID != mainNewID && remaining[oldID] == 0 {
			if err := albummeta.DeleteAlbumMeta(oldID); err != nil {
				logf("WARN", "删除旧专辑元数据失败 "+oldID+"："+err.Error())
			}
		}
	}
}

// albumRecomputeResult 是局部专辑重算的完整结果。
// ExtraRecs/ExtraBases 是同一受影响目录里未被直接编辑、但整组投票变化后
// 需要一起写回的曲目及其原始基线；调用方应把它们和 recs/bases 合并保存。
type albumRecomputeResult struct {
	Reid       map[string]map[string]bool
	ExtraRecs  []model.Track
	ExtraBases []model.Track
}

// appendAlbumRecomputeExtras 把重算发现需要同步的同组曲目追加到保存批次。
func appendAlbumRecomputeExtras(recs, bases []model.Track, updates albumRecomputeResult) ([]model.Track, []model.Track) {
	if len(updates.ExtraRecs) == 0 {
		return recs, bases
	}
	saveRecs := make([]model.Track, 0, len(recs)+len(updates.ExtraRecs))
	saveRecs = append(saveRecs, recs...)
	saveRecs = append(saveRecs, updates.ExtraRecs...)
	saveBases := make([]model.Track, 0, len(bases)+len(updates.ExtraBases))
	saveBases = append(saveBases, bases...)
	saveBases = append(saveBases, updates.ExtraBases...)
	return saveRecs, saveBases
}

func applyAlbumGroupInfo(t *model.Track, info artistmeta.AlbumGroupInfo) {
	t.AlbumID = info.AlbumID
	// artist_id 与 album_id 同源：按歌手范围批量下载 / 修复 / 重试读的是
	// 曲目 artist_id，只改 album_id 会让这些歌当场漏掉，等下次扫描才自愈。
	t.ArtistID = info.ArtistID
	t.AlbumArtist = info.AlbumArtist
	t.SetAlbumArtistKind(info.Kind)
	t.SetAlbumArtistShare(info.Share)
	t.SetIsSingle(info.Single)
}

func albumGroupSharedFieldsEqual(a, b model.Track) bool {
	return a.AlbumID == b.AlbumID &&
		a.ArtistID == b.ArtistID &&
		a.AlbumArtist == b.AlbumArtist &&
		a.AlbumArtistKind == b.AlbumArtistKind &&
		a.AlbumArtistShare == b.AlbumArtistShare &&
		a.IsSingle == b.IsSingle
}

func addAlbumReid(reid map[string]map[string]bool, oldID, newID string) {
	if oldID == newID || newID == "" {
		return
	}
	if reid[oldID] == nil {
		reid[oldID] = map[string]bool{}
	}
	reid[oldID][newID] = true
}

// recomputeAlbumIDsForRecs 在标签编辑写入后，按扫描口径整组重算 recs 的
// album_id / artist_id / 专辑艺人字段。
// 扫描流程：先做「未分类专辑」兜底名归并，再按 {album_dir, album_name} 分组、
// 组内 AlbumArtistOf 投票出专辑艺人，整组共享一个 album_id（及其同源的
// artist_id）。这里重建同样的过程——all 是曲库全量曲目，被编辑曲目用本次
// 写入后的 rec 覆盖——逐组投票算新值。必须整组算：逐首拿 artist_main 会让
// 合辑 / feat 专辑按演唱者当场裂成 N 张单曲卡。
// 专辑名或专辑艺人任一变化都要重算（专辑艺人变了组内投票结果就变了）。
// 返回 旧 album_id → 该旧组裂出的新 album_id 集合；新 id 与旧 id 相同时不记录。
func recomputeAlbumIDsForRecs(all, recs []model.Track) map[string]map[string]bool {
	return recomputeAlbumIDsForRecsWithPeers(all, recs).Reid
}

// recomputeAlbumIDsForRecsWithPeers 与 recomputeAlbumIDsForRecs 同口径，但同时
// 找出受影响目录里未编辑、却因整组投票/成员变化而需要同步的曲目。
// 修改 recs 的专辑共享字段，并为每个变化的未编辑成员返回更新后的记录和基线。
func recomputeAlbumIDsForRecsWithPeers(all, recs []model.Track) albumRecomputeResult {
	if len(recs) == 0 {
		return albumRecomputeResult{}
	}
	// 本次涉及的目录；投票组成员取目录内全部曲目（含未被编辑的同名曲目）。
	dirs := map[string]bool{}
	for _, rec := range recs {
		if ad := artistmeta.AlbumDirOf(rec); ad != "" {
			dirs[ad] = true
		}
	}
	// 视图必须是副本：兜底名归并会就地改 album_name / album_display，直接改
	// 曲库内存对象会让前端立刻显示错名。
	origByID := map[string]model.Track{}
	view := map[string]model.Track{}
	for _, t := range all {
		if dirs[artistmeta.AlbumDirOf(t)] && t.ID != "" {
			origByID[t.ID] = t.Clone()
			view[t.ID] = t.Clone()
		}
	}
	for _, rec := range recs {
		if rec.ID != "" {
			view[rec.ID] = rec.Clone()
		}
	}
	flat := make([]model.Track, 0, len(view))
	for _, t := range view {
		flat = append(flat, t)
	}
	// 与扫描一致：分组前先把「未分类专辑（目录名）」归并到目录真实专辑名，
	// 否则兜底名曲目会单独成组，投票成员比扫描少，算出的 id 与下次扫描不同。
	artistmeta.NormalizeFallbackAlbumNames(flat)
	for _, t := range flat {
		if t.ID != "" {
			view[t.ID] = t
		}
	}
	type groupKey struct{ dir, name string }
	groups := map[groupKey][]model.Track{}
	for _, t := range flat {
		k := groupKey{artistmeta.AlbumDirOf(t), t.AlbumName}
		groups[k] = append(groups[k], t)
	}
	// 同一组的投票结果只算一次（整组 50 首就投票 50 次纯属浪费）。
	infos := map[groupKey]artistmeta.AlbumGroupInfo{}
	groupInfo := func(k groupKey, g []model.Track) artistmeta.AlbumGroupInfo {
		if info, ok := infos[k]; ok {
			return info
		}
		info := artistmeta.AlbumGroupInfoOf(g)
		infos[k] = info
		return info
	}
	reid := map[string]map[string]bool{}
	recIDs := map[string]bool{}
	for _, rec := range recs {
		if rec.ID != "" {
			recIDs[rec.ID] = true
		}
	}
	for i := range recs {
		rec := &recs[i]
		vt, ok := view[rec.ID]
		if !ok {
			continue
		}
		k := groupKey{artistmeta.AlbumDirOf(vt), vt.AlbumName}
		g := groups[k]
		if len(g) == 0 {
			continue
		}
		info := groupInfo(k, g)
		if info.AlbumID == "" {
			continue
		}
		old := rec.AlbumID
		applyAlbumGroupInfo(rec, info)
		addAlbumReid(reid, old, info.AlbumID)
	}
	// 目录内所有分组都可能是“离开后的旧组”或“加入后的新组”，按同一投票
	// 口径重算。未编辑成员只有共享字段真的变化时才写回，避免无意义落盘。
	var extraRecs, extraBases []model.Track
	for k, g := range groups {
		if len(g) == 0 {
			continue
		}
		info := groupInfo(k, g)
		if info.AlbumID == "" {
			continue
		}
		for _, vt := range g {
			if vt.ID == "" || recIDs[vt.ID] {
				continue
			}
			orig, ok := origByID[vt.ID]
			if !ok {
				continue
			}
			updated := orig.Clone()
			applyAlbumGroupInfo(&updated, info)
			if albumGroupSharedFieldsEqual(orig, updated) {
				continue
			}
			addAlbumReid(reid, orig.AlbumID, info.AlbumID)
			extraRecs = append(extraRecs, updated)
			extraBases = append(extraBases, orig.Clone())
		}
	}
	return albumRecomputeResult{Reid: reid, ExtraRecs: extraRecs, ExtraBases: extraBases}
}
