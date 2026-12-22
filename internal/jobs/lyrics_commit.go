package jobs

// 歌词写入后的统一收口：重算曲目状态、保留人工标记、合并落库并触发曲库缓存失效。
// 写文件本身仍由调用方决定（HTTP 编辑器 vs 任务候选保存），但写完之后不能各拼一套。

import (
	"path/filepath"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// LyricConfig 保留 jobs 包的导出名；实际类型在 model，便于 albummeta 回调共用。
type LyricConfig = model.LyricConfig

func lyricConfigToObj(c LyricConfig) map[string]any {
	return model.NoteParams{"bi": c.Bi, "write_instrumental_lrc": c.WriteInstrumentalLRC}
}

// LyricCommit 是一次歌词写入后的落库参数。
type LyricCommit struct {
	Track  model.Track
	Base   model.Track
	Path   string
	Config LyricConfig

	// EditedAt 由用户编辑路径使用；任务保存时 fix.SaveLyricWithOptions 已经写过。
	EditedAt bool
	// SetTrans 用于候选保存：歌词换了，来源标记必须跟着换。
	SetTrans *bool
	// ClearTrans 用于占位歌词：原来的「官方译文」结论不再成立。
	ClearTrans bool
	// ApplyManual 用于 HTTP 编辑器；任务路径由 RecheckTrack 自行保留人工标记。
	ApplyManual bool
	// Repo 是本次写入使用的曲目仓储；调用方注入各自 Runtime 的仓储，
	// 留空时退回默认 library.Tracks（兼容直接调用）。
	Repo library.TrackRepository
}

// CommitLyrics 在歌词文件已经写成功后统一收口。
// 返回的新记录已 Recheck；SaveTracks 内部会重置曲库缓存。
func CommitLyrics(cmd LyricCommit) (model.Track, error) {
	rec := cmd.Track.Obj()
	path := cmd.Path
	if path == "" {
		path = core.Str(rec["lrc_path"])
	}
	if path != "" {
		rec["lrc_path"] = path
		rec["lrc_name"] = filepath.Base(path)
	}
	if cmd.EditedAt {
		rec["edited_at"] = time.Now().Unix()
	}
	if cmd.SetTrans != nil {
		rec["lrc_trans"] = *cmd.SetTrans
	}
	if cmd.ClearTrans {
		delete(rec, "lrc_trans")
	}

	fresh := RecheckTrack(model.TrackFromObj(rec), path, cmd.Config).Obj()
	if cmd.ApplyManual {
		fix.ApplyManual(fresh, fix.ManualOf(rec), nil)
	}
	freshTrack := model.TrackFromObj(fresh)
	repo := cmd.Repo
	if repo == nil {
		repo = library.Tracks
	}
	if err := repo.SaveTracks([]model.Track{freshTrack}, []model.Track{cmd.Base}); err != nil {
		return model.Track{}, err
	}
	return freshTrack, nil
}
