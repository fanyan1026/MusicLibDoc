package httpapi

// 曲目级访问校验：所有按 track id 取曲目并落盘/读取歌词或元数据的 handler 共用。
// 判定顺序固定为「存在性 → 库内路径边界 → 当前用户 ACL」，错误码只有这一处。

import (
	"net/http"

	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

const lyricsPathOutsideMsg = "曲目或歌词路径不在音乐目录内"

// trackByIDChecked 取出曲目并校验路径边界与 ACL，返回 false 表示已回写错误响应。
// outsideMsg 仅保留各接口既有的中文兼容文案，错误码与判定逻辑不分化。
func (s *Server) trackByIDChecked(w http.ResponseWriter, r *http.Request, id, outsideMsg string) (model.Track, bool) {
	track, err := s.trackByIDError(r, id, outsideMsg)
	if err != nil {
		httpkit.WriteHandlerError(w, err)
		return model.Track{}, false
	}
	return track, true
}

// trackByIDError 是 trackByIDChecked 的返回值式内核；错误码、状态码与文案
// 只在下面这一处定义，旧包装与迁移后的 handler 共用。
func (s *Server) trackByIDError(r *http.Request, id, outsideMsg string) (model.Track, *httpkit.HandlerError) {
	track, found := s.repo().GetTrack(id)
	if !found {
		return model.Track{}, httpkit.NewHandlerError(404, "track_not_found", "曲目不存在", nil)
	}
	// 与 1.8.38 app.py 的 _track_or_err 一致：只允许曲库里的音乐目录内文件
	if !s.repo().LrcPathOK(track) {
		return model.Track{}, httpkit.NewHandlerError(403, "track_path_outside_library", outsideMsg, nil)
	}
	if !TrackACLAllows(r, track) {
		return model.Track{}, httpkit.NewHandlerError(403, "track_access_denied", "当前用户无权访问该曲目", nil)
	}
	return track, nil
}
