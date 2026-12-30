package httpapi

// 最近入库查询解析与读模型兼容包装。条目组装与访客脱敏已下沉到 internal/app。

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// intakeListQuery 是最近入库的查询条件。
type intakeListQuery struct {
	limit, offset  int
	scope          string
	source, status string
}

func intakeAlbumKey(p string) string {
	return app.IntakeAlbumKey(p)
}

func intakePage(all []intake.Entry, offset, limit int) ([]intake.Entry, bool) {
	return app.IntakePage(all, offset, limit)
}

// parseIntakeQuery 解析 limit/offset/scope 与老接口的过滤条件。
func parseIntakeQuery(r *http.Request) intakeListQuery {
	q := intakeListQuery{limit: 50}
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		// Query 里是字符串，core.NumOr 不解析字符串；0 必须被当成 0（不截断），
		// 不能再回落到默认 50。
		if n, cerr := strconv.Atoi(raw); cerr == nil {
			q.limit = n
		}
		if q.limit < 0 {
			q.limit = 50
		}
		if q.limit > 1200 {
			q.limit = 1200
		}
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("offset")); raw != "" {
		if n, cerr := strconv.Atoi(raw); cerr == nil && n > 0 {
			q.offset = n
		}
	}
	q.scope = r.URL.Query().Get("scope")
	q.source = r.URL.Query().Get("source")
	q.status = r.URL.Query().Get("status")
	return q
}

// intakeItem 把一条账本记录转成前端条目，命中曲库时再补曲目状态。
func intakeItem(r *http.Request, e intake.Entry, albumCounts map[string]int, tracks map[string]model.Track) app.IntakeItemView {
	return app.BuildIntakeItem(e, albumCounts, tracks, GatewayViewer(r))
}

func viewerAlbumKey(r *http.Request, key string) string {
	return app.ViewerAlbumKey(GatewayViewer(r), key)
}

// pathBaseName 保留包内兼容入口，跨平台取文件名规则归 app。
func pathBaseName(p string) string {
	return app.PathBaseName(p)
}

// maskViewerNoteText 把备注自由文本里出现的绝对路径替换成文件名；仅对只读访客，
// 管理员/本机登录原样保留便于诊断。
func maskViewerNoteText(r *http.Request, text string, hints ...string) string {
	return app.MaskViewerNoteText(GatewayViewer(r), text, hints...)
}

// maskNoteText 保留包内兼容入口，路径脱敏规则归 app。
func maskNoteText(text string, hints ...string) string {
	return app.MaskNoteText(text, hints...)
}

// maskViewerParamValue 递归脱敏结构化备注参数；仅对只读访客。
func maskViewerParamValue(r *http.Request, key string, v interface{}, hints ...string) interface{} {
	return app.MaskViewerParamValue(GatewayViewer(r), key, v, hints...)
}

// maskViewerNoteParams 脱敏结构化备注参数；仅对只读访客。
func maskViewerNoteParams(r *http.Request, params model.NoteParams, hints ...string) model.NoteParams {
	return app.MaskViewerNoteParams(GatewayViewer(r), params, hints...)
}

// maskViewerNoteParts 逐段脱敏结构化备注：文本与参数都不向只读访客暴露绝对路径。
func maskViewerNoteParts(r *http.Request, parts []intake.NotePart, hints ...string) []app.IntakeNotePartView {
	return app.MaskViewerNoteParts(GatewayViewer(r), parts, hints...)
}
