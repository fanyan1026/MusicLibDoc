package httpapi

// 最近入库的查询解析与条目组装。

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// intakeListQuery 是最近入库的查询条件。
type intakeListQuery struct {
	limit, offset  int
	scope          string
	source, status string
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

// intakeSelect 按 scope 取全集、算每张专辑的条数，再切页。
func intakeSelect(led *intake.Ledger, q intakeListQuery) ([]intake.Entry, int, map[string]int, bool) {
	var all []intake.Entry
	switch q.scope {
	case "queue", "pending":
		// 前端把待确认视图叫 pending，旧调用叫 queue：两者都是「已入账、未人工确认」的队列。
		all = led.Queue(0)
	case "confirmed":
		all = led.Confirmed(0)
	default:
		// 不带 scope 的老接口也按完整集合算 total；limit 只控制返回条数。
		all = led.List(0, q.source, q.status)
	}
	counts := map[string]int{}
	for _, e := range all {
		counts[intakeAlbumKey(e.Dst)]++
	}
	entries, hasMore := intakePage(all, q.offset, q.limit)
	return entries, len(all), counts, hasMore
}

// intakeTracksByPath 读一份「入库路径 → 曲目」索引，供附状态用。
func intakeTracksByPath() map[string]core.Obj {
	tracks := map[string]core.Obj{}
	store.DbRead(func(db core.Obj) {
		for _, raw := range store.DbTracks(db) {
			t, ok := raw.(core.Obj)
			if !ok {
				continue
			}
			if p := core.Str(t["path"]); p != "" {
				tracks[p] = t
			}
		}
	})
	return tracks
}

// intakeItem 把一条账本记录转成前端条目，命中曲库时再补曲目状态。
func intakeItem(r *http.Request, e intake.Entry, albumCounts map[string]int, tracks map[string]core.Obj) core.Obj {
	o := core.Obj{
		"id": e.ID, "at": e.At, "source": e.Source,
		"src": viewerPath(r, e.Src), "dst": viewerPath(r, e.Dst), "size": e.Size,
		// path 是前端「改标签 / 改路径」用的当前文件路径。接口早期只给 dst，
		// 工作台按 path 禁用按钮，导致最近入库的「改标签」永远点不动。
		"path":   viewerPath(r, e.Dst),
		"status": e.Status, "note": e.Note, "review": e.Review,
		"job_id": e.JobID,
	}
	if len(e.NoteParts) > 0 {
		o["note_parts"] = intakeNoteParts(e.NoteParts)
	}
	key := intakeAlbumKey(e.Dst)
	// album_key 用来把同一专辑目录的条目归到一起。管理员仍拿完整路径兼容旧前端；
	// 只读访客只能拿到按目录派生的稳定哈希，避免从最近入库列表推出音乐库绝对路径。
	o["album_key"] = viewerAlbumKey(r, key)
	if n := albumCounts[key]; n > 0 {
		o["album_count"] = n
	}
	if len(e.Sidecars) > 0 {
		// 只报文件名：完整路径对用户没意义，还占屏幕。
		names := make([]interface{}, 0, len(e.Sidecars))
		for _, sc := range e.Sidecars {
			names = append(names, filepath.Base(sc))
		}
		o["sidecars"] = names
	}
	if t, ok := tracks[e.Dst]; ok {
		// 库里记录还在但文件已经被撤走/手删：索引是旧的，不能报成“已入库”。
		if _, err := os.Stat(e.Dst); err == nil {
			intakeLibFields(o, t)
		} else {
			o["file_missing"] = true
		}
	}
	return o
}

// viewerAlbumKey 返回最近入库响应里的专辑归并键：管理员保留完整目录路径，
// 访客只拿不可逆哈希，同一目录的条目仍归到同一组，不同目录即使同名也不碰撞。
func viewerAlbumKey(r *http.Request, key string) string {
	if !GatewayViewer(r) {
		return key
	}
	sum := sha256.Sum256([]byte(key))
	return "album-" + hex.EncodeToString(sum[:8])
}

// intakeNoteParts 把结构化备注片段转成前端格式。
func intakeNoteParts(parts []intake.NotePart) []interface{} {
	out := make([]interface{}, 0, len(parts))
	for _, p := range parts {
		part := core.Obj{"note_code": p.Code, "text": p.Text}
		if len(p.Params) > 0 {
			part["note_params"] = p.Params
		}
		out = append(out, part)
	}
	return out
}

// intakeLibFields 回填曲库现值：状态、歌词、自动处理次数与标签现值。
func intakeLibFields(o core.Obj, t core.Obj) {
	o["in_library"] = true
	o["track_status"] = core.Str(t["status"])
	o["lrc"] = core.Str(t["lrc_path"]) != "" || core.Str(t["inline_key"]) != ""
	o["auto_at"] = core.NumOr(t["auto_at"], 0)
	o["auto_try"] = core.NumOr(t["auto_try"], 0)
	o["issues"] = t["issues"]
	o["album"] = core.Str(t["album"])
	// 工作台要显示改标签后的标题：tag_title 是文件里的真实标题，name 是入库时
	// 的文件名，改完标题后 name 不会变，只回填 name 会看着像没保存。
	title := core.Str(t["tag_title"])
	if title == "" {
		title = core.Str(t["name"])
	}
	o["title"] = title
	// 工作台改标签要拿库里现值回填（文件标签与曲库索引同源，扫描后一致）。
	o["tag_title"] = core.Str(t["tag_title"])
	o["tag_artist"] = core.Str(t["tag_artist"])
	o["tag_album"] = core.Str(t["tag_album"])
	o["album_artist_tag"] = core.Str(t["album_artist_tag"])
	o["artist"] = core.Str(t["artist"])
	o["track_no"] = core.Str(t["track_no"])
	o["disc"] = core.Str(t["disc"])
}
