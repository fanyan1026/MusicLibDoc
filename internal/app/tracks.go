package app

// 曲库写入：单曲标记、批量标记。
//
// handler 只管解请求、校验协议（有没有 id、ids 空不空），业务判断（哪些标记可改、
// 改完怎么回显）与落盘都在这里。落盘成功后统一让投影缓存失效，避免下一次读
// 还拿旧快照。

import (
	"errors"
	"fmt"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

// ErrUnsupportedFlag 表示标记名不在允许的几种之内。
// 哨兵错误只用来让上层 errors.Is 分流，真正给用户看的文案由 handler 按错误码渲染。
var ErrUnsupportedFlag = errors.New("unsupported flag")

// ErrTrackNotFound 表示曲目不存在（可能还没扫描）。
var ErrTrackNotFound = errors.New("track not found")

// FlagBatchParams 是批量标记回显文案的占位参数。
type FlagBatchParams struct {
	N       int `json:"n"`
	Skipped int `json:"skipped"`
}

// FlagSkipped 是批量标记时单首曲目的跳过原因，字段保持旧 JSON 协议。
type FlagSkipped struct {
	ID           string          `json:"id"`
	Name         string          `json:"name,omitempty"`
	Reason       string          `json:"reason"`
	ReasonCode   string          `json:"reason_code"`
	ReasonParams *fix.FlagParams `json:"reason_params,omitempty"`
}

// FlagBatch 批量标记的结果：成功/跳过的明细与回显文案。
type FlagBatch struct {
	Tracks  []interface{}
	Skipped []FlagSkipped
	Msg     string
	Code    string
	Params  FlagBatchParams
}

// FlagTrack 改单首曲目的标记。ok=false 时 code/msg/params 说明为什么拒绝
// （例如「不能标记纯音乐」），err 只表示落盘失败。
func (s *Service) FlagTrack(id, flag string, val, dryRun bool) (rec model.Track, code, msg string, params fix.FlagParams, ok bool, err error) {
	track, found := s.repo().GetTrack(id)
	if !found {
		return model.Track{}, "", "", fix.FlagParams{}, false, ErrTrackNotFound
	}
	raw := track.Obj()
	// 带读取基线落盘：标记只改 flags/manual 相关字段，后台任务在这期间
	// 写入的 lrc_path、标签、核对结论不能被整条记录覆盖。
	ok, code, msg, params = fix.SetFlag(raw, flag, val, dryRun)
	if !ok {
		return model.Track{}, code, msg, params, false, nil
	}
	// 历史脏数据：旧版本可能把清空的 issues 存成 JSON null，这里无论取消还是
	// 标记都归一成 []，既修复库里的脏数据，也保证返回前端的记录不会让
	// t.issues.length 抛「Cannot read properties of null」。
	scan.SetIssues(raw, scan.IssueList(raw))
	if !dryRun {
		if err := s.repo().SaveTracks([]model.Track{model.TrackFromObj(raw)}, []model.Track{track}); err != nil {
			return model.Track{}, "", "", fix.FlagParams{}, false, err
		}
		s.InvalidateLibrary()
	}
	return model.TrackFromObj(raw), code, msg, params, true, nil
}

// FlagTracks 批量改标记。flag 必须是 instrumental/perfect/notbilingual/clear
// 之一，否则返回 ErrUnsupportedFlag。
func (s *Service) FlagTracks(ids []string, flag string, val, dryRun bool) (FlagBatch, error) {
	switch flag {
	case "instrumental", "perfect", "notbilingual", "clear":
	default:
		return FlagBatch{}, ErrUnsupportedFlag
	}
	tracks, skipped, updated, bases := applyFlagBatch(s.repo(), ids, flag, val, dryRun)
	if len(updated) > 0 && !dryRun {
		// 一次落盘；带读取基线，避免覆盖并发任务刚写入的其它字段。
		if err := s.repo().SaveTracks(updated, bases); err != nil {
			return FlagBatch{}, err
		}
		s.InvalidateLibrary()
	}
	msg, code := flagBatchMessage(flag, len(tracks), len(skipped))
	return FlagBatch{Tracks: tracks, Skipped: skipped, Msg: msg, Code: code,
		Params: FlagBatchParams{N: len(tracks), Skipped: len(skipped)}}, nil
}

// applyFlagBatch 逐条改标记，返回成功与跳过的明细以及待落盘记录和读取基线。
func applyFlagBatch(repo library.TrackRepository, ids []string, flag string, val, dryRun bool) (tracks []interface{}, skipped []FlagSkipped, updated, updatedBases []model.Track) {
	tracks = []interface{}{}
	skipped = []FlagSkipped{}
	for _, id := range ids {
		baseTrack, found := repo.GetTrack(id)
		if !found {
			skipped = append(skipped, FlagSkipped{ID: id, Reason: "曲目不存在（可能还没扫描）", ReasonCode: "track_not_found"})
			continue
		}
		rec := baseTrack.Obj()
		if flag == "clear" {
			// 与 1.8.38 批量「取消标记」一致：三种人工标记一起撤销
			for _, n := range []string{"instrumental", "perfect", "notbilingual"} {
				// dryRun 必须原样传下去，不能写死 true：SetFlag 在 dryRun 时会先把
				// rec 换成副本，撤销只落在被丢弃的副本上——批量「取消标记」会一路
				// 返回成功，落盘却还是原来那三条已标记记录。
				fix.SetFlag(rec, n, false, dryRun)
			}
			scan.SetIssues(rec, scan.IssueList(rec)) // 归一历史 null issues
			updated = append(updated, model.TrackFromObj(rec))
			updatedBases = append(updatedBases, baseTrack)
			tracks = append(tracks, rec)
			continue
		}
		if ok, code, msg, params := fix.SetFlag(rec, flag, val, dryRun); ok {
			scan.SetIssues(rec, scan.IssueList(rec)) // 同单曲入口：归一历史 null issues
			updated = append(updated, model.TrackFromObj(rec))
			updatedBases = append(updatedBases, baseTrack)
			tracks = append(tracks, rec)
		} else {
			skipped = append(skipped, FlagSkipped{ID: id, Name: core.Str(rec["name"]), Reason: msg, ReasonCode: code,
				ReasonParams: &params})
		}
	}
	return tracks, skipped, updated, updatedBases
}

// flagBatchMessage 组装回显文案与 message_code，保持与前端既有约定一致。
func flagBatchMessage(flag string, done, skipped int) (string, string) {
	label := map[string]string{"perfect": "标记已处理", "instrumental": "标记纯音乐",
		"notbilingual": "标记非双语", "clear": "取消标记"}[flag]
	msg := label + fmt.Sprintf(" %d 首", done)
	if skipped > 0 {
		msg += fmt.Sprintf("，跳过 %d 首", skipped)
	}
	code := map[string]string{
		"perfect": "flag_batch_perfect", "instrumental": "flag_batch_instrumental",
		"notbilingual": "flag_batch_notbilingual", "clear": "flag_batch_clear",
	}[flag]
	return msg, code
}
