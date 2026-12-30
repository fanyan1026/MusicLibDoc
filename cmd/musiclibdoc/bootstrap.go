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

// wireBootstrapHooks 在生产入口显式把 main 提供的曲库存取、日志与人工标记实现
// 注入 internal/scan、internal/match 与 internal/albummeta，避免这些包反向依赖 main，
// 也避免 init() 在测试或工具进程里隐式改全局状态。main 与 cmd 测试各自显式调用一次。
func wireBootstrapHooks() {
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
	scan.ManualOf = func(rec model.Track) *model.Manual {
		return fix.ManualOf(&rec)
	}
	scan.ApplyManual = func(rec model.Track, manual, recManual *model.Manual) model.Track {
		if out := fix.ApplyManual(&rec, manual, recManual); out != nil {
			return *out
		}
		return rec
	}
	scan.ApplyVerdict = func(rec *model.Track, rules string) bool {
		return fix.ApplyVerdict(rec, rules)
	}
	scan.ApplyCompare = func(rec *model.Track, rules string) bool {
		return fix.ApplyCompare(rec, rules)
	}
	// 带类型化的曲目列表与专辑规范名表供 scan / match / albummeta 共用。
	scan.TrackList = trackListTyped
	scan.TrackListReadOnly = trackListTyped
	scan.LoadAlbumMeta = albummeta.LoadAlbumMeta

	match.TrackList = trackListTyped
	match.LoadAlbumMeta = albummeta.LoadAlbumMeta
	match.TrackSlotMap = matchTrackSlotMap
	match.AlbumSongsMeta = albumSongsMeta

	albummeta.TrackList = trackListTyped
	albummeta.TrackByID = library.Tracks.GetTrack
	albummeta.SaveTrackBatch = library.Tracks.SaveTracks
	albummeta.RecheckTrack = jobs.RecheckTrack
	albummeta.ApplyManual = func(rec *model.Track, manual, recManual *model.Manual) {
		fix.ApplyManual(rec, manual, recManual)
	}
	albummeta.ManualOf = func(rec model.Track) *model.Manual {
		return fix.ManualOf(&rec)
	}
	albummeta.Logf = store.Logf

	// 艺人归一化为单向注入：provider 不能反向依赖 scan，由装配层推入。
	provider.ArtistNormKey = scan.ArtistNormKey
}

// albumSongsMeta 返回平台专辑详情里的类型化曲目表；无详情返回 nil。
func albumSongsMeta(cfg *provider.Runtime, source, albumID string) []core.SongMeta {
	det := albummeta.AlbumDetailFor(cfg, source, albumID)
	if det == nil || len(det.SongsMeta) == 0 {
		return nil
	}
	return det.SongsMeta
}

// matchTrackSlotMap 把 match 类型化专辑元数据投影为 albummeta 的专辑记录再映射槽位。
func matchTrackSlotMap(tracks []model.Track, meta match.AlbumMeta) (map[string]*match.Slot, string) {
	songs := make([]interface{}, len(meta.Songs))
	for i, s := range meta.Songs {
		songs[i] = s
	}
	songsMeta := make([]interface{}, 0, len(meta.SongsMeta))
	for _, s := range meta.SongsMeta {
		songsMeta = append(songsMeta, map[string]any{"id": s.ID, "name": s.Name, "duration": s.Duration})
	}
	album := model.Album{
		Name: meta.Name, Artist: meta.Artist, Source: meta.Source, PlatformID: meta.ID, Manual: meta.Manual,
		Extra: map[string]any{"state": meta.State, "songs": songs, "songs_meta": songsMeta},
	}
	slots, kind := albummeta.TrackSlotMap(tracks, album)
	out := make(map[string]*match.Slot, len(slots))
	for id, s := range slots {
		slot := match.Slot{No: s.No, Title: s.Title, SongID: s.SongID, Duration: s.Duration, How: s.How}
		out[id] = &slot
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

// trackListTyped 直接返回类型化曲目切片，供 scan / match / albummeta 等已类型化的内部接口共用。
func trackListTyped() []model.Track {
	var out []model.Track
	library.Tracks.Each(func(t model.Track) {
		out = append(out, t)
	})
	return out
}
