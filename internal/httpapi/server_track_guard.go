package httpapi

// 曲目级访问校验：所有按 track id 取曲目并落盘/读取歌词或元数据的 handler 共用。
// 判定顺序固定为「存在性 → 库内路径边界 → 当前用户 ACL」，错误码只有这一处。

import (
	"net/http"

	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

const lyricsPathOutsideMsg = "曲目或歌词路径不在音乐目录内"

// trackByIDError 是所有按 track id 读取曲目接口的唯一校验入口；
// 错误码、状态码与文案只在这里定义。outsideMsg 仅保留各接口既有的中文兼容文案。
func (s *Server) trackByIDError(r *http.Request, id, outsideMsg string) (model.Track, error) {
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
