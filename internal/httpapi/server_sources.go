package httpapi

// 平台状态页：平台清单、开关状态、可选连通性探测。
// 平台差异与探测逻辑在 internal/app，这里只做方法/参数校验与响应映射。

import (
	"net/http"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
)

func (s *Server) sources(r *http.Request) (httpkit.Response, error) {
	// 探测可能耗时数十秒并对外请求，只允许 POST /api/sources/probe；
	// 这里显式拒绝 GET probe，避免静默降级成「只有列表、没有探测结果」。
	if strings.TrimSpace(r.URL.Query().Get("probe")) != "" {
		return httpkit.Response{}, httpkit.NewHandlerError(http.StatusMethodNotAllowed,
			"probe_requires_post", "平台探测已改为 POST /api/sources/probe", nil).
			WithHeader("Allow", http.MethodPost)
	}
	return httpkit.Response{Body: app.SourcesSnapshot()}, nil
}

// sourcesProbe 是平台连通性探测：会并发打多个平台，只接受 POST。
func (s *Server) sourcesProbe(r *http.Request) (httpkit.Response, error) {
	return httpkit.Response{Body: app.SourcesProbe(r.Context())}, nil
}
