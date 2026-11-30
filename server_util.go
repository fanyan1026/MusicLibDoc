package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, Obj{"ok": false, "error": msg, "message": msg})
}

// csvCell 防止 CSV 公式注入：Excel/表格软件会把以 = + - @ 或制表符开头的单元格当公式执行。
func csvCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		s = "'" + s
	}
	return "\"" + strings.ReplaceAll(s, "\"", "\"\"") + "\""
}

func readBody(r *http.Request) Obj {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	var out Obj
	if len(body) > 0 {
		_ = json.Unmarshal(body, &out)
	}
	if out == nil {
		out = Obj{}
	}
	return out
}

// trackLrcPathOK：曲目的音频和歌词都必须落在配置的音乐目录内。
// 之前 /api/lyrics 只校验音频 path 却读 lrc_path，其它歌词接口干脆不校验，
// 曲目记录被写坏（或 lrc_path 指到库外）时能读到 / 改写库外的任意 .lrc。
func trackLrcPathOK(rec Obj) bool {
	dirs := parseStringList(loadConfig()["music_dirs"])
	if !safeInside(str(rec["path"]), dirs) {
		return false
	}
	if lp := str(rec["lrc_path"]); lp != "" && !safeInside(lp, dirs) {
		return false
	}
	return true
}

// sameStringList 比较两份字符串列表是否包含同样的行（顺序无关）。
// 用于判断设置页送来的 artist_aliases 是否真的变化，避免无谓地重置曲库视图缓存。
func sameStringList(a, b interface{}) bool {
	count := map[string]int{}
	for _, s := range parseStringList(a) {
		s = strings.TrimSpace(s)
		if s != "" {
			count[s]++
		}
	}
	for _, s := range parseStringList(b) {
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

func trackHasInfo(rec Obj) bool {
	for _, i := range issueList(rec) {
		if str(i["level"]) == "info" {
			return true
		}
	}
	return false
}

func computeStats(db Obj) Obj {
	// 必须在调用方已持有的 dbRead 回调内只读传入的 db，不能在这里再调用
	// trackList()/dbRead：Go RWMutex 不允许读者在写者等待时递归获取读锁，
	// 否则 /api/status 会和一笔 saveTrack/ReplaceDB 永久互等。
	tracks := dbTracks(db)
	st := Obj{"tracks": 0, "missing": 0, "bad": 0, "warn": 0, "info": 0, "ok": 0,
		"orphan_lrc": 0, "instrumental": 0}
	missing, bad, warn, info, ok, inst, trackCount := 0, 0, 0, 0, 0, 0, 0
	for _, tv := range tracks {
		t, isObj := tv.(Obj)
		if !isObj {
			continue
		}
		trackCount++
		hasLrc := str(t["lrc_path"]) != ""
		isInst, _ := t["instrumental"].(bool)
		if !hasLrc && !isInst {
			missing++
		}
		switch str(t["status"]) {
		case "bad":
			bad++
		case "warn":
			warn++
		default:
			if trackHasInfo(t) {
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

// mergeSameTimeForPlay：把同一时间戳的连续两行并成一条多行文本（英文在上、中文在下）。
func mergeSameTimeForPlay(entries []Entry) []interface{} {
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
		out = append(out, Obj{"t": e.Start, "text": text})
	}
	return out
}

var startedAt = time.Now()
