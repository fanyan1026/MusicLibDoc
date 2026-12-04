package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func WriteJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func WriteErr(w http.ResponseWriter, code int, msg string) {
	WriteJSON(w, code, core.Obj{"ok": false, "error": msg, "message": msg})
}

// CSVCell 防止 CSV 公式注入：Excel/表格软件会把以 = + - @ 或制表符开头的单元格当公式执行。
func CSVCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		s = "'" + s
	}
	return "\"" + strings.ReplaceAll(s, "\"", "\"\"") + "\""
}

const MaxRequestBodyBytes = 4 << 20

func ReadBody(r *http.Request) (core.Obj, int, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, MaxRequestBodyBytes+1))
	if err != nil {
		return nil, http.StatusBadRequest, fmt.Errorf("读取请求体失败")
	}
	if len(body) > MaxRequestBodyBytes {
		return nil, http.StatusRequestEntityTooLarge, fmt.Errorf("请求体不能超过 4 MiB")
	}
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return core.Obj{}, 0, nil
	}
	var out core.Obj
	if err := json.Unmarshal(body, &out); err != nil || out == nil {
		return nil, http.StatusBadRequest, fmt.Errorf("请求体必须是一个有效的 JSON 对象，且不能包含尾随数据")
	}
	return out, 0, nil
}

func ReadBodyOrReject(w http.ResponseWriter, r *http.Request) (core.Obj, bool) {
	body, status, err := ReadBody(r)
	if err != nil {
		WriteErr(w, status, err.Error())
		return nil, false
	}
	return body, true
}

// SameStringList 比较两份字符串列表是否包含同样的行（顺序无关）。
// 用于判断设置页送来的 artist_aliases 是否真的变化，避免无谓地重置曲库视图缓存。
func SameStringList(a, b interface{}) bool {
	count := map[string]int{}
	for _, s := range core.ParseStringList(a) {
		s = strings.TrimSpace(s)
		if s != "" {
			count[s]++
		}
	}
	for _, s := range core.ParseStringList(b) {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		count[s]--
		if count[s] < 0 {
			return false
		}
	}
	for _, n := range count {
		if n != 0 {
			return false
		}
	}
	return true
}

func TrackHasInfo(rec core.Obj) bool {
	for _, i := range scan.IssueList(rec) {
		if core.Str(i["level"]) == "info" {
			return true
		}
	}
	return false
}

func ComputeStats(db core.Obj) core.Obj {
	// 必须在调用方已持有的 dbRead 回调内只读传入的 db，不能在这里再调用
	// jobs.TrackList()/dbRead：Go RWMutex 不允许读者在写者等待时递归获取读锁，
	// 否则 /api/status 会和一笔 saveTrack/ReplaceDB 永久互等。
	tracks := store.DbTracks(db)
	st := core.Obj{"tracks": 0, "missing": 0, "bad": 0, "warn": 0, "info": 0, "ok": 0,
		"orphan_lrc": 0, "instrumental": 0}
	missing, bad, warn, info, ok, inst, trackCount := 0, 0, 0, 0, 0, 0, 0
	for _, tv := range tracks {
		t, isObj := tv.(core.Obj)
		if !isObj {
			continue
		}
		trackCount++
		hasLrc := core.Str(t["lrc_path"]) != ""
		isInst, _ := t["instrumental"].(bool)
		if !hasLrc && !isInst {
			missing++
		}
		switch core.Str(t["status"]) {
		case "bad":
			bad++
		case "warn":
			warn++
		default:
			if TrackHasInfo(t) {
				info++
			} else {
				ok++
			}
		}
		if isInst {
			inst++
		}
	}
	st["tracks"] = trackCount
	st["missing"], st["bad"], st["warn"], st["info"], st["ok"], st["instrumental"] = missing, bad, warn, info, ok, inst
	if v, ok := db["orphans"]; ok {
		switch x := v.(type) {
		case []interface{}:
			st["orphan_lrc"] = len(x)
		case []string:
			st["orphan_lrc"] = len(x)
		}
	}
	if v, ok := db["updated"]; ok {
		st["updated"] = v
	}
	return st
}

// MergeSameTimeForPlay：把同一时间戳的连续两行并成一条多行文本（英文在上、中文在下）。
func MergeSameTimeForPlay(entries []core.Entry) []interface{} {
	var out []interface{}
	i := 0
	for i < len(entries) {
		e := entries[i]
		text := e.Text
		if i+1 < len(entries) && entries[i+1].Start == e.Start {
			text = e.Text + "\n" + entries[i+1].Text
			i += 2
		} else {
			i++
		}
		out = append(out, core.Obj{"t": e.Start, "text": text})
	}
	return out
}

var startedAt = time.Now()
