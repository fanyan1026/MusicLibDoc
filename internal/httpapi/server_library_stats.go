package httpapi

// 曲库统计只读接口：聚合与缓存已下沉 internal/app，这里只做响应映射。

import (
	"net/http"

	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
)

func (s *Server) libraryStats(r *http.Request) (httpkit.Response, error) {
	return httpkit.Response{Body: s.appSvc().Catalog.LibraryStats()}, nil
}
