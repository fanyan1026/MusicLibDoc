package main

// 命令行的一次性管理动作（数据目录、账号、设置向导等），由 main 负责装配与调度。

import (
	"fmt"
	"os"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/httpapi"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/match"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/notify"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// init 把 main 提供的曲库存取、日志与人工标记实现注入 internal/scan、
// internal/match 与 internal/albummeta，避免这些包反向依赖 main。
func init() {
	// 平台清单也在这里单向注入 store：store 不能 import provider（provider 依赖
	// store 的日志），所以由装配层把注册表推给它。配置默认键、Cookie 白名单、
	// 预览缓存键从此都跟着注册表走，新增平台不必再改 store。
	store.SetProviderKeys(provider.Names(), provider.CookieKeys(), provider.OptInKeys()...)
	httpapi.Logf = store.Logf
	notify.Logf = store.Logf
	jobs.Logf = store.Logf
	jobs.JobLogf = store.LogfJob
	scan.Logf = store.Logf
	fix.Logf = store.Logf
	scan.CloneObj = core.CloneObj
	scan.ManualOf = scanManualOf
	scan.ApplyManual = scanApplyManual
	scan.ApplyVerdict = scanApplyVerdict
	scan.ApplyCompare = scanApplyCompare
	// trackList 一次遍历把类型化曲目转成视图对象，避免 ListTracks 深拷贝后再
	// TracksToObj 二次复制；scan 另有只读浅层版本供 /api/library 视图构建。
	trackList := trackListObjList
	scan.TrackList = trackList
	scan.TrackListReadOnly = trackListReadOnlyObjList
	scan.LoadAlbumMeta = albummeta.LoadAlbumMeta

	match.TrackList = trackListTyped
	match.LoadAlbumMeta = albummeta.LoadAlbumMetaTyped
	match.TrackSlotMap = matchTrackSlotMap
	match.AlbumSongsMeta = albumSongsMeta

	albummeta.TrackList = trackList
	albummeta.TrackByID = func(id string) map[string]any {
		t, ok := library.Tracks.GetTrack(id)
		if !ok {
			return nil
		}
		return t.Obj()
	}
	albummeta.SaveTrackBatch = func(recs, bases []map[string]any) error {
		return library.Tracks.SaveTracks(model.TracksFromObj(recs), model.TracksFromObj(bases))
	}
	albummeta.RecheckTrack = jobs.RecheckTrack
	albummeta.ApplyManual = scanApplyManual
	albummeta.ManualOf = scanManualOf
	albummeta.Logf = store.Logf

	// 艺人归一化为单向注入：provider 不能反向依赖 scan，由装配层推入。
	provider.ArtistNormKey = scan.ArtistNormKey
}

// scanManualOf / scanApplyManual 等是 scan、albummeta 尚未类型化前的装配层适配：
// 两侧仍以 raw map 交接，fix 已改用 model.Track 与 fix.Manual。adapter 就地
// 覆盖 raw map，保持 scan 调用方忽略返回值的原地修改语义；scan 迁移后删除。
func scanManualOf(rec map[string]any) map[string]any {
	if rec == nil {
		return nil
	}
	parsed := model.TrackFromObj(rec)
	return manualToRaw(fix.ManualOf(&parsed))
}

func manualFromRaw(src map[string]any) *fix.Manual {
	if src == nil {
		return nil
	}
	parsed := model.TrackFromObj(map[string]any{"manual": src})
	return fix.ManualOf(&parsed)
}

func manualToRaw(m *fix.Manual) map[string]any {
	if m == nil {
		return nil
	}
	out := map[string]any{}
	if m.Instrumental {
		out["instrumental"] = true
		if m.InstrumentalAt != 0 {
			out["instrumental_at"] = m.InstrumentalAt
		}
	}
	if m.NotBilingual {
		out["notbilingual"] = true
		if m.NotBilingualSig != "" {
			out["notbilingual_sig"] = m.NotBilingualSig
		}
		if m.NotBilingualAt != 0 {
			out["notbilingual_at"] = m.NotBilingualAt
		}
	}
	if m.Perfect {
		out["perfect"] = true
		if m.PerfectSig != "" {
			out["perfect_sig"] = m.PerfectSig
		}
		if m.PerfectAt != 0 {
			out["perfect_at"] = m.PerfectAt
		}
	}
	return out
}

// overwriteRaw 把 typed 结果写回调用方持有的 raw map，兼容原地修改约定。
func overwriteRaw(dst, src map[string]any) {
	for k := range dst {
		delete(dst, k)
	}
	for k, v := range src {
		dst[k] = v
	}
}

func scanApplyManual(rec map[string]any, manual, recManual map[string]any) map[string]any {
	if rec == nil {
		return nil
	}
	track := model.TrackFromObj(rec)
	fix.ApplyManual(&track, manualFromRaw(manual), manualFromRaw(recManual))
	overwriteRaw(rec, track.Obj())
	return rec
}

func scanApplyVerdict(rec map[string]any, rules string) bool {
	if rec == nil {
		return false
	}
	track := model.TrackFromObj(rec)
	changed := fix.ApplyVerdict(&track, rules)
	overwriteRaw(rec, track.Obj())
	return changed
}

func scanApplyCompare(rec map[string]any, rules string) bool {
	if rec == nil {
		return false
	}
	track := model.TrackFromObj(rec)
	changed := fix.ApplyCompare(&track, rules)
	overwriteRaw(rec, track.Obj())
	return changed
}

// albumSongsMeta 返回平台专辑详情里的类型化曲目表；无详情返回 nil。
func albumSongsMeta(cfg *provider.Runtime, source, albumID string) []core.SongMeta {
	det := albummeta.AlbumDetailFor(cfg, source, albumID)
	if det == nil || len(det.SongsMeta) == 0 {
		return nil
	}
	return det.SongsMeta
}

// matchTrackSlotMap 暂作 match 类型化槽位与 albummeta 旧 raw 槽位对齐实现之间的
// 适配器；albummeta.TrackSlotMap 迁移为类型化签名后删除本函数。
func matchTrackSlotMap(tracks []model.Track, meta match.AlbumMeta) (map[string]*match.Slot, string) {
	rawTracks := make([]map[string]any, len(tracks))
	for i, t := range tracks {
		rawTracks[i] = t.Obj()
	}
	songs := make([]interface{}, len(meta.Songs))
	for i, s := range meta.Songs {
		songs[i] = s
	}
	songsMeta := make([]interface{}, 0, len(meta.SongsMeta))
	for _, s := range meta.SongsMeta {
		songsMeta = append(songsMeta, map[string]any{"id": s.ID, "name": s.Name, "duration": s.Duration})
	}
	rawMeta := map[string]any{
		"id": meta.ID, "source": meta.Source, "name": meta.Name, "artist": meta.Artist,
		"manual": meta.Manual, "state": meta.State,
		"songs": songs, "songs_meta": songsMeta,
	}
	rawSlots, kind := albummeta.TrackSlotMap(rawTracks, rawMeta)
	out := make(map[string]*match.Slot, len(rawSlots))
	for id, s := range rawSlots {
		out[id] = &match.Slot{
			No:       int(core.NumOr(s["no"], 0)),
			Title:    core.Str(s["title"]),
			SongID:   core.Str(s["song_id"]),
			Duration: core.NumOr(s["duration"], 0),
			How:      core.Str(s["how"]),
		}
	}
	return out, kind
}

// applyCLIActions 顺序执行所有管理动作，最后再决定要不要继续起服务。
// 不能在前一个动作返回 false 时立刻 return：同时传 --set-music-dirs 和
// --set-username 且没带 --serve 时，后面的动作会被整个跳过。
func applyCLIActions(o *cliOptions) bool {
	keepMusic := applyMusicDirFlags(o.addMusic, o.setMusic, o.serve)
	keepAdmin := applyAdminFlags(o.username, o.adminPass, o.serve)
	keepReset := applyResetAuth(o.resetAuth, o.resetSet, o.serve)
	keepRepair := applyRepairDBFlag(o.repairDB, o.serve)
	return keepMusic && keepAdmin && keepReset && keepRepair
}

// applyRepairDBFlag 处理 --repair-db：先备份当前 SQLite 曲库，再清理损坏 JSON 行。
// 运行前需停止服务（否则写事务拿不到锁会明确拒绝）；修复后默认退出，带 --serve 再起服务。
func applyRepairDBFlag(repair, serve bool) bool {
	if !repair {
		return true
	}
	backup, removed, err := store.RepairLibraryDB()
	if err != nil {
		fmt.Println("曲库修复失败：" + err.Error())
		os.Exit(1)
	}
	if removed == 0 {
		fmt.Printf("曲库检查完成：未发现损坏记录；原库已备份到 %s\n", backup)
	} else {
		fmt.Printf("曲库修复完成：已清理损坏记录 %d 条；原库已备份到 %s\n", removed, backup)
	}
	return serve
}

// applyMusicDirFlags 处理 --add-music-dir / --set-music-dirs。
// 返回 false 表示动作已完成且不需要继续起服务。
func applyMusicDirFlags(addMusicDir, setMusicDirs string, serve bool) bool {
	if addMusicDir == "" && setMusicDirs == "" {
		return true
	}
	cfg := store.LoadConfig()
	var dirs []string
	src := addMusicDir
	if setMusicDirs != "" {
		src = setMusicDirs
		dirs = nil
	} else {
		dirs = append(dirs, store.MusicDirs(cfg)...)
	}
	for _, part := range strings.FieldsFunc(src, func(r rune) bool { return r == '\n' || r == '\r' || r == ';' }) {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		dup := false
		for _, d := range dirs {
			if d == p {
				dup = true
				break
			}
		}
		if !dup {
			dirs = append(dirs, p)
		}
	}
	cfg["music_dirs"] = toAnySlice(dirs)
	store.MarkMusicDirsUserSet(cfg)
	if _, ok := cfg["providers"]; !ok {
		// 首次写配置时平台清单来自注册表，新增平台不用再回来补这里。
		names := provider.Names()
		m := map[string]any{}
		for _, n := range names {
			m[n] = true
		}
		cfg["providers"] = m
	}
	if _, ok := cfg["min_match_score"]; !ok {
		cfg["min_match_score"] = 65
	}
	if err := store.SaveConfig(cfg); err != nil {
		fmt.Println("写入音乐目录失败：", err)
		os.Exit(1)
	}
	fmt.Println("音乐目录已保存：", strings.Join(dirs, " | "))
	return serve
}

// applyAdminFlags 处理 --set-username / --set-password。
func applyAdminFlags(setUsername, adminPass string, serve bool) bool {
	if setUsername == "" && adminPass == "" {
		return true
	}
	cfg := store.LoadConfig()
	if user := strings.TrimSpace(setUsername); user != "" {
		cfg["username"] = user
	}
	if adminPass != "" {
		if msg := httpapi.PasswordPolicyError(adminPass); msg != "" {
			fmt.Println(msg)
			os.Exit(1)
		}
		store.SetPassword(cfg, adminPass)
		store.ClearSetupCode(cfg)
		cfg["must_change_password"] = false
		store.RemoveInitialPasswordFile()
	}
	if err := store.SaveConfig(cfg); err != nil {
		fmt.Println("写入管理员账号失败：", err)
		os.Exit(1)
	}
	fmt.Println("管理员账号已保存：", core.CfgStr(cfg, "username"))
	return serve
}

// applyResetAuth 处理 --reset-auth。
func applyResetAuth(resetAuth string, present, serve bool) bool {
	if !present {
		return true
	}
	cfg := store.LoadConfig()
	if resetAuth == "" {
		delete(cfg, "access_token")
		delete(cfg, "access_token_hash")
		delete(cfg, "must_change_password")
	} else {
		if msg := httpapi.PasswordPolicyError(resetAuth); msg != "" {
			fmt.Println(msg)
			os.Exit(1)
		}
		store.SetPassword(cfg, resetAuth)
		cfg["must_change_password"] = false
	}
	if err := store.SaveConfig(cfg); err != nil {
		fmt.Println("重置失败：", err)
		os.Exit(1)
	}
	if resetAuth == "" {
		fmt.Println("已清除登录密码：下次启动会重新生成内置 admin 账号和随机初始密码")
	} else {
		store.RemoveInitialPasswordFile()
		fmt.Println("已重置登录密码（config.json 中保存的是哈希，不是明文）")
	}
	fmt.Println("账号：", store.LoadConfigSnapshot().Username)
	return serve
}

// trackListObjList 一次遍历把类型化曲目转成视图对象，避免 ListTracks 深拷贝
// 后再 TracksToObj 二次复制：十万首库每次视图构建能省掉一整份全库克隆。
func trackListObjList() []map[string]any {
	var out []map[string]any
	library.Tracks.Each(func(t model.Track) {
		out = append(out, t.Obj())
	})
	return out
}

// trackListTyped 直接返回类型化曲目切片，供 match 等已类型化的内部接口使用。
func trackListTyped() []model.Track {
	var out []model.Track
	library.Tracks.Each(func(t model.Track) {
		out = append(out, t)
	})
	return out
}

// trackListReadOnlyObjList 供 /api/library 视图构建：字段形态与 trackListObjList
// 一致，但只浅层复制 raw，嵌套 issues/verify/extra 只读共享。builder 不回写
// 这些对象，十万首首屏构建/刷新能少做一轮逐曲深拷贝。
func trackListReadOnlyObjList() []map[string]any {
	out := make([]map[string]any, 0)
	library.Tracks.Each(func(t model.Track) {
		out = append(out, t.Obj(true))
	})
	return out
}
