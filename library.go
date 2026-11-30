package main

// 曲库视图：歌手 → 专辑 → 曲目。字段名与前端 app.js 完全对齐。

import (
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

var coverNames = []string{
	"cover.jpg", "cover.jpeg", "cover.png", "cover.gif", "cover.webp",
	"folder.jpg", "folder.jpeg", "folder.png", "folder.gif",
	"front.jpg", "front.jpeg", "front.png", "front.gif",
	"poster.jpg", "poster.jpeg", "poster.png",
	"album.jpg", "album.jpeg", "album.png",
	"albumart.jpg", "albumart.png", "album_art.jpg", "album_art.png",
	"封面.jpg", "封面.jpeg", "封面.png", "专辑封面.jpg", "专辑封面.png", "海报.jpg", "海报.png",
}

var coverHints = []string{
	"cover", "front", "folder", "poster", "albumart", "album_art", "artwork",
	"封面", "专辑封面", "海报",
}

// 这些多半是封底、碟面、扫描件或截图；只有目录里没有更像封面的图时才会兜底使用。
var coverLowPriority = []string{
	"back", "disc", "cd", "fanart", "banner", "thumb", "screenshot",
	"sample", "booklet", "scan", "inlay", "tray", "waveform", "spectrogram", "logo",
}

var coverExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true,
}

type coverCacheEntry struct {
	path   string
	dirMod int64
}

var (
	coverMu    sync.Mutex
	coverCache = map[string]coverCacheEntry{}
)

func coverDirMod(dir string) int64 {
	if st, err := os.Stat(dir); err == nil {
		return st.ModTime().UnixNano()
	}
	return 0
}

// coverKey 把 top 一起放进缓存键：同一目录在专辑页（top=true，允许任意图片兜底）
// 与单曲页（top=false，只认常见封面名）可能选出不同封面，不能混用同一条缓存。
func coverKey(dir string, top bool) string {
	if top {
		return dir + "\x00top"
	}
	return dir + "\x00single"
}

func coverCached(dir string, top bool) (string, bool) {
	mod := coverDirMod(dir)
	coverMu.Lock()
	defer coverMu.Unlock()
	v, ok := coverCache[coverKey(dir, top)]
	if !ok || v.dirMod != mod {
		return "", false
	}
	return v.path, true
}

func coverStore(dir, path string, top bool) {
	coverMu.Lock()
	key := coverKey(dir, top)
	if path == "" {
		// 不缓存“没有封面”。目录里随后补了 cover.jpg 时，mtime 可能还在同一时间粒度内，
		// 缓存空结果会让新图片一直识别不到。
		delete(coverCache, key)
	} else {
		coverCache[key] = coverCacheEntry{path: path, dirMod: coverDirMod(dir)}
	}
	coverMu.Unlock()
}

func coverClear() {
	coverMu.Lock()
	coverCache = map[string]coverCacheEntry{}
	coverMu.Unlock()
}

func hasAnyWord(name string, words []string) bool {
	for _, w := range words {
		if strings.Contains(name, w) {
			return true
		}
	}
	return false
}

// findCoverInPick 在当前目录选出优先级最高的图片；top 为 true 时才允许“任意图片”兜底。
// 返回空表示当前目录没有合适图片。
func findCoverInPick(albumDir string, top bool) string {
	entries, err := os.ReadDir(albumDir)
	if err != nil {
		return ""
	}
	type cand struct {
		path string
		rank int
		name string
	}
	var cands []cand
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := strings.ToLower(e.Name())
		if strings.HasPrefix(name, ".") {
			continue
		}
		ext := strings.ToLower(filepath.Ext(name))
		if !coverExts[ext] {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > coverMaxSourceBytes {
			continue
		}
		rank := 2
		for _, n := range coverNames {
			if name == n {
				rank = 0
				break
			}
		}
		if rank != 0 && hasAnyWord(name, coverHints) {
			rank = 1
		}
		if hasAnyWord(name, coverLowPriority) {
			rank = 3
		}
		if rank == 2 && !top {
			continue
		}
		cands = append(cands, cand{path: filepath.Join(albumDir, e.Name()), rank: rank, name: name})
	}
	if len(cands) == 0 {
		return ""
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].rank != cands[j].rank {
			return cands[i].rank < cands[j].rank
		}
		return cands[i].name < cands[j].name
	})
	return cands[0].path
}

func findCoverDepth(albumDir string, depth int, top bool) string {
	if albumDir == "" || depth > 3 {
		return ""
	}
	if p := findCoverInPick(albumDir, top); p != "" {
		return p
	}
	entries, err := os.ReadDir(albumDir)
	if err != nil {
		return ""
	}
	var dirs []string
	for _, e := range entries {
		// 只往常见的碟/扫描/封面子目录里找，避免把整棵音乐库当成一张专辑来扫。
		if e.IsDir() {
			n := strings.ToLower(e.Name())
			if hasAnyWord(n, []string{"cd", "disc", "disk", "scan", "cover", "art", "图片", "封面"}) {
				dirs = append(dirs, e.Name())
			}
		}
	}
	sort.Strings(dirs)
	for _, d := range dirs {
		if p := findCoverDepth(filepath.Join(albumDir, d), depth+1, false); p != "" {
			return p
		}
	}
	return ""
}

// findCover 查找专辑目录封面。albumDir 是一张专辑的目录时，任意图片都可以兜底；
// 单曲目录传 top=false，只认常见封面名和关键词名，避免把歌手照、截图当成封面。
func findCover(albumDir string, top bool) string {
	if p, ok := coverCached(albumDir, top); ok {
		return p
	}
	path := findCoverDepth(albumDir, 0, top)
	coverStore(albumDir, path, top)
	return path
}

func visibleIssues(t Obj) []Obj {
	renameOn := renameAudioOn()
	var out []Obj
	for _, i := range issueList(t) {
		extra := getExtra(i)
		if b, _ := extra["hidden"].(bool); b {
			continue
		}
		if b, _ := extra["rename_only"].(bool); b && !renameOn {
			continue
		}
		if str(i["label"]) == "" {
			// 复制一份再补 label：库里这条 issue 可能正被别的请求读，原地改会撞 map 并发
			cp := copyObj(i)
			cp["label"] = issueLabels[str(i["code"])]
			out = append(out, cp)
			continue
		}
		out = append(out, i)
	}
	return out
}

func albumStats(tracks []Obj) Obj {
	stat := Obj{"tracks": len(tracks), "ok": 0, "bad": 0, "warn": 0, "missing": 0, "no_timeline": 0,
		"encoding": 0, "timeline": 0, "filename": 0, "tag": 0, "issues": 0, "instrumental": 0,
		"verified": 0, "verify_bad": 0, "info": 0}
	inc := func(k string) {
		v, _ := stat[k].(int)
		stat[k] = v + 1
	}
	for _, t := range tracks {
		switch str(t["status"]) {
		case "ok":
			inc("ok")
		case "bad":
			inc("bad")
		case "warn":
			inc("warn")
		}
		if b, _ := t["instrumental"].(bool); b {
			inc("instrumental")
		}
		if v, ok := t["verify"].(Obj); ok && str(v["status"]) != "" {
			inc("verified")
			st := str(v["status"])
			if st == "wrong" || st == "warn" {
				inc("verify_bad")
			}
		}
		vis := visibleIssues(t)
		for range vis {
			inc("issues")
		}
		hasInfo := false
		for _, i := range vis {
			if str(i["level"]) == "info" {
				hasInfo = true
			}
			switch str(i["code"]) {
			case "lyric_missing":
				inc("missing")
			case "no_timeline":
				inc("no_timeline")
			case "encoding_bad":
				inc("encoding")
			case "timeline_invalid":
				inc("timeline")
			case "filename_mismatch":
				inc("filename")
			case "tag_mismatch":
				inc("tag")
			}
		}
		if hasInfo {
			inc("info")
		}
	}
	return stat
}

// coverURL 返回专辑封面 URL。先搜目录独立文件，目录没有时兜底从音频文件内嵌封面读取。
func coverURL(albumID, dir string, top bool, tracks []Obj) string {
	cover := findCover(dir, top)
	if cover == "" {
		cover = coverFromEmbedded(tracks)
	}
	if cover == "" {
		return ""
	}
	mt := "0"
	if st, err := os.Stat(cover); err == nil {
		// 纳秒级版本号：同一秒内替换封面时浏览器不会继续拿旧的缓存图。
		mt = itoa(st.ModTime().UnixNano())
	}
	return "/api/cover?album=" + albumID + "&v=" + mt
}

// coverFromEmbedded 从专辑曲目中取第一首有内嵌封面的 track，落地成临时 jpg 缓存并返回路径。
// 只在目录里找不到任何封面文件时才调用。
func coverFromEmbedded(tracks []Obj) string {
	if len(tracks) == 0 {
		return ""
	}
	for _, t := range tracks {
		// 新格式：cover_embedded_path = 落地文件路径（string）
		if p := str(t["cover_embedded_path"]); p != "" {
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
		// 兼容旧库：cover_embedded 是 []byte，json roundtrip 后变成 base64 string
		// 或 []interface{}。此时就地落地文件 + 回写路径。
		var data []byte
		switch v := t["cover_embedded"].(type) {
		case []byte:
			data = v
		case []interface{}:
			buf := make([]byte, 0, len(v))
			for _, x := range v {
				if n, ok := x.(float64); ok {
					buf = append(buf, byte(n))
				}
			}
			data = buf
		case string:
			// json.Unmarshal([]byte) → base64 string
			if b, err := base64.StdEncoding.DecodeString(v); err == nil {
				data = b
			}
		}
		if len(data) == 0 || len(data) > 200*1024 {
			continue
		}
		path := coverEmbeddedPath(str(t["path"]))
		if _, err := os.Stat(path); err == nil {
			return path
		}
		if err := os.WriteFile(path, data, 0o644); err == nil {
			return path
		}
	}
	return ""
}

// coverEmbeddedPath 为内嵌封面生成稳定缓存路径。用源音频文件路径做签名，
// 保证同一音频的内嵌封面不会重复落地；源文件替换封面时 mtime 变了也会走同一路径
// （内嵌封面替换频率极低，简单覆盖即可）。
func coverEmbeddedPath(audioPath string) string {
	sum := md5.Sum([]byte(audioPath))
	return filepath.Join(store.DataDir(), "covers", "embedded-"+hex.EncodeToString(sum[:])+".jpg")
}

// coverEmbeddedForAlbum 从 album view 对象（libraryCache 里的裁剪结果）出发，
// 用其中的 track ids 去完整 tracks 库里查 track → 取 cover_embedded → 落地兜底。
func coverEmbeddedForAlbum(al Obj) string {
	// al["tracks"] 是 buildLibrary 里 L571 放的裁剪 view 对象，只有 id/name 等。
	views, ok := al["tracks"].([]interface{})
	if !ok || len(views) == 0 {
		return ""
	}
	ids := make([]string, 0, len(views))
	for _, v := range views {
		if o, ok := v.(Obj); ok {
			ids = append(ids, str(o["id"]))
		}
	}
	if len(ids) == 0 {
		return ""
	}
	// 从完整 tracks 库按需取目标 track 的 cover_embedded。
	var fullTracks []Obj
	dbRead(func(db Obj) {
		for _, id := range ids {
			t := dbTracks(db)
			if raw, ok := t[id]; ok {
				if rec, ok := raw.(Obj); ok {
					fullTracks = append(fullTracks, rec)
				}
			}
		}
	})
	if len(fullTracks) == 0 {
		return ""
	}
	return coverFromEmbedded(fullTracks)
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}

func buildLibrary(tracks []Obj, orphans []string, albumMeta Obj) Obj {
	if albumMeta == nil {
		albumMeta = Obj{}
	}
	// 每次重建曲库都清封面缓存，避免扫描前/扫后缓存里残留的空值持续命中。
	// 目录封面查找本身很轻量（stat + glob 图片文件），重建的这点开销可忽略。
	coverClear()
	aliases := loadArtistAliasMap()
	artistsMap := Obj{}
	albumsMap := Obj{}
	byAlbum := map[string][]Obj{}
	albumOrder := []string{}
	for _, t := range tracks {
		aid := str(t["album_id"])
		if aid == "" {
			continue
		}
		if _, ok := byAlbum[aid]; !ok {
			albumOrder = append(albumOrder, aid)
		}
		byAlbum[aid] = append(byAlbum[aid], t)
	}
	for _, albumID := range albumOrder {
		ts := byAlbum[albumID]
		first := ts[0]
		aa := albumArtistOf(ts, aliases)
		name := ""
		if existing := strings.TrimSpace(str(first["album_artist"])); existing != "" {
			name = canonicalArtistName(parseArtist(existing).Main, aliases)
		} else {
			name = aa.Main
		}
		kind := str(first["album_artist_kind"])
		if kind == "" {
			kind = aa.Kind
		}
		artistID := shortHash(artistNormKey(name))
		if _, ok := artistsMap[artistID]; !ok {
			artistsMap[artistID] = Obj{"id": artistID, "name": name, "albums": []interface{}{}, "cover": ""}
		}
		var meta Obj
		if m, ok := albumMeta[albumID].(Obj); ok {
			meta = m
		} else {
			meta = Obj{}
		}
		dir := str(first["album_dir"])
		artistName := name
		if str(meta["artist"]) != "" {
			artistName = str(meta["artist"])
		}
		single, _ := first["is_single"].(bool)
		if !single && len(ts) == 1 && strings.TrimSpace(str(first["album_artist_tag"])) == "" {
			single = true
		}
		alb := Obj{
			"id": albumID, "artist": artistName, "artist_id": artistID,
			"artist_kind": kind, "dir": dir, "tracks": []interface{}{},
			"single": single,
		}
		albumsMap[albumID] = alb
		a := artistsMap[artistID].(Obj)
		a["albums"] = append(a["albums"].([]interface{}), albumID)
	}
	for _, albumID := range albumOrder {
		ts := byAlbum[albumID]
		var meta Obj
		if m, ok := albumMeta[albumID].(Obj); ok {
			meta = m
		} else {
			meta = Obj{}
		}
		a := albumsMap[albumID].(Obj)
		dirName := str(ts[0]["album_name"])
		if dirName == "" {
			dirName = str(ts[0]["album"])
		}
		if dirName == "" {
			dirName = "未知专辑"
		}
		applied := false
		if b, _ := meta["manual"].(bool); b {
			applied = true
		}
		if st := str(meta["state"]); st == "auto" || st == "auto_version" {
			applied = true
		}
		if str(meta["name"]) != "" && meta["state"] == nil {
			if b, _ := meta["ambiguous"].(bool); !b {
				applied = true
			}
		}
		name := dirName
		suggest := ""
		if applied && str(meta["name"]) != "" {
			name = str(meta["name"])
		} else if str(meta["name"]) != "" {
			suggest = str(meta["name"])
		}
		state := str(meta["state"])
		if state == "" {
			if str(meta["name"]) != "" && applied {
				state = "auto"
			} else if len(meta) == 0 {
				state = "none"
			} else {
				state = "review"
			}
		}
		a["name"] = name
		a["suggest"] = suggest
		a["state"] = state
		a["version_diff"] = numOr(meta["version_diff"], 0)
		a["dir_name"] = dirName
		a["name_source"] = str(meta["source"])
		a["platform_id"] = str(meta["id"])
		a["manual"] = meta["manual"] == true
		a["ambiguous"] = meta["ambiguous"] == true
		a["title_rate"] = numOr(meta["title_rate"], 0)
		a["title_hits"] = numOr(meta["title_hits"], 0)
		a["version_count"] = numOr(meta["version_count"], 0)
		a["year"] = numOr(meta["year"], 0)
		a["tracks_total"] = numOr(meta["tracks_total"], 0)
		songs := 0
		if s, ok := meta["songs"].([]interface{}); ok {
			songs = len(s)
		}
		a["songs_total"] = songs
		a["meta_score"] = numOr(meta["score"], 0)
		a["cover"] = ""
	}
	albums := make([]Obj, 0, len(albumsMap))
	byAlbumAll := map[string][]Obj{}
	for _, t := range tracks {
		byAlbumAll[str(t["album_id"])] = append(byAlbumAll[str(t["album_id"])], t)
	}
	for _, albumID := range albumOrder {
		a := albumsMap[albumID].(Obj)
		tr := append([]Obj{}, byAlbumAll[albumID]...)
		sort.SliceStable(tr, func(i, j int) bool {
			di, dj := numOr(tr[i]["disc"], 0), numOr(tr[j]["disc"], 0)
			if di != dj {
				return di < dj
			}
			ti, tj := str(tr[i]["track_no"]), str(tr[j]["track_no"])
			if ti != tj {
				return ti < tj
			}
			return str(tr[i]["name"]) < str(tr[j]["name"])
		})
		discs := map[float64]bool{}
		for _, x := range tr {
			if d := numOr(x["disc"], 0); d != 0 {
				discs[d] = true
			}
		}
		a["discs"] = len(discs)
		views := make([]interface{}, 0, len(tr))
		for _, x := range tr {
			verify := Obj{"status": "", "sim": 0, "source": "", "at": 0}
			if v, ok := x["verify"].(Obj); ok {
				verify = Obj{"status": str(v["status"]), "sim": numOr(v["sim"], 0),
					"source": str(v["source"]), "at": numOr(v["at"], 0)}
			}
			compare := Obj{"verdict": "", "cov": 0, "detail": "", "at": 0}
			if v, ok := x["compare"].(Obj); ok {
				compare = Obj{"verdict": str(v["verdict"]), "cov": numOr(v["cov"], 0),
					"detail": str(v["detail"]), "at": numOr(v["at"], 0)}
			}
			instrumental, _ := x["instrumental"].(bool)
			title := str(x["title"])
			if title == "" {
				title = str(x["name"])
			}
			artistRaw := str(x["artist_raw"])
			if artistRaw == "" {
				artistRaw = str(x["artist"])
			}
			var feat interface{} = x["artist_feat"]
			if feat == nil {
				feat = ""
			}
			issues := visibleIssues(x)
			issList := make([]interface{}, 0, len(issues))
			for _, i := range issues {
				issList = append(issList, i)
			}
			views = append(views, Obj{
				"id":           str(x["id"]),
				"name":         str(x["name"]),
				"title":        title,
				"artist_raw":   artistRaw,
				"artist_feat":  feat,
				"instrumental": instrumental,
				"verify":       verify,
				"compare":      compare,
				"duration":     numOr(x["duration"], 0),
				"status":       str(x["status"]),
				"disc":         numOr(x["disc"], 0),
				"track_no":     str(x["track_no"]),
				"lrc_name":     orDefault(str(x["lrc_name"]), lrcNameOf(str(x["lrc_path"]))),
				"lrc_lines":    numOr(x["lrc_lines"], 0),
				"inline_key":   str(x["inline_key"]),
				"lyric_review": str(x["lyric_review"]),
				"issues":       issList,
			})
		}
		a["tracks"] = views
		a["stats"] = albumStats(tr)
		single, _ := a["single"].(bool)
		a["cover"] = coverURL(albumID, str(a["dir"]), !single, tr)
		ids := make([]interface{}, 0, len(tr))
		for _, x := range tr {
			ids = append(ids, str(x["id"]))
		}
		a["track_ids"] = ids
		a["path"] = a["dir"]
		albums = append(albums, a)
	}
	var artists []Obj
	for _, v := range artistsMap {
		a := v.(Obj)
		var albs []Obj
		for _, al := range albums {
			if str(al["artist_id"]) == str(a["id"]) {
				albs = append(albs, al)
			}
		}
		a["albums"] = albs
		a["album_count"] = len(albs)
		cover := ""
		for _, al := range albs {
			if str(al["cover"]) != "" {
				cover = str(al["cover"])
				break
			}
		}
		a["cover"] = cover
		var ids []interface{}
		for _, al := range albs {
			ids = append(ids, str(al["id"]))
		}
		a["album_ids"] = ids
		artists = append(artists, a)
	}
	sort.Slice(artists, func(i, j int) bool { return str(artists[i]["name"]) < str(artists[j]["name"]) })
	for _, a := range artists {
		total, missing, issues := 0, 0, 0
		albs, _ := a["albums"].([]Obj)
		for _, al := range albs {
			st, _ := al["stats"].(Obj)
			total += int(numOr(st["tracks"], 0))
			missing += int(numOr(st["missing"], 0))
			issues += int(numOr(st["issues"], 0))
		}
		a["stats"] = Obj{"albums": len(albs), "tracks": total, "missing": missing, "issues": issues}
	}
	sort.Slice(albums, func(i, j int) bool {
		if str(albums[i]["artist"]) != str(albums[j]["artist"]) {
			return str(albums[i]["artist"]) < str(albums[j]["artist"])
		}
		return str(albums[i]["name"]) < str(albums[j]["name"])
	})
	orph := orphans
	if len(orph) > 200 {
		orph = orph[:200]
	}
	orphView := make([]interface{}, 0, len(orph))
	for _, p := range orph {
		orphView = append(orphView, Obj{"path": p, "name": filepath.Base(p)})
	}
	return Obj{"artists": artists, "albums": albums, "orphans": orphView, "orphan_count": len(orphans)}
}
