package organize

// 随行文件：同名歌词与专辑封面。
//
// 背景：入库只搬音频的话，歌进了库、现成的 .lrc 和 cover.jpg 还留在待整理目录，
// 用户还得手动去找回来。这里把「同一首歌的歌词」和「同一张专辑的封面」认出来，
// 落位时跟着音频一起复制。它们不参与路径计算，路径永远只看标签与模板。

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// 封面只认这几个常见名。不猜「任意图片」——专辑目录里的扫描图、内页图
// 塞进去只会让播放器抓到错误的封面。
var coverStems = []string{"cover", "folder", "front", "album", "albumart", "封面", "专辑封面"}

var coverExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".webp": true, ".bmp": true,
}

// SidecarsFor 找一首歌的随行文件：同目录同名 .lrc、同目录的专辑封面图。
// 找不到就返回空串——没有不是错误。
// 只接受普通文件：待整理目录里的软链歌词/封面必须跳过，否则整理时会把
// 库外文件内容复制进音乐库（音频与目录已由 collectAudio 做同样过滤）。
func SidecarsFor(audioPath string) (lyric, cover string) {
	dir := filepath.Dir(audioPath)
	stem := strings.ToLower(strings.TrimSuffix(filepath.Base(audioPath), filepath.Ext(audioPath)))
	ents, err := os.ReadDir(dir)
	if err != nil {
		return "", ""
	}
	var covers []string
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		ext := strings.ToLower(filepath.Ext(name))
		base := strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))
		// 歌词：同名基名 + .lrc，扩展与大小写都不敏感
		// （不少站给的是 .LRC，或者歌名首字母大写跟标签不一致）。
		if lyric == "" && ext == ".lrc" && base == stem {
			if p := filepath.Join(dir, name); isRegularFileNoFollow(p) {
				lyric = p
			}
		}
		if coverExts[ext] {
			p := filepath.Join(dir, name)
			if !isRegularFileNoFollow(p) {
				continue
			}
			for _, cs := range coverStems {
				if base == cs {
					covers = append(covers, name)
					break
				}
			}
		}
	}
	if len(covers) > 0 {
		// 多个封面时优先 jpg（兼容性最好），其余按名字排，保证同一目录每次选同一张。
		sort.SliceStable(covers, func(i, j int) bool {
			ji := isJpeg(covers[i])
			jj := isJpeg(covers[j])
			if ji != jj {
				return ji
			}
			return covers[i] < covers[j]
		})
		cover = filepath.Join(dir, covers[0])
	}
	return lyric, cover
}

func isJpeg(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return ext == ".jpg" || ext == ".jpeg"
}

// isRegularFileNoFollow 用 Lstat 判断路径本身是不是普通文件（不跟随最后一级软链）。
// 随行文件、CUE 解析都只应消费普通文件，避免待整理目录里的软链把库外内容带进来。
func isRegularFileNoFollow(p string) bool {
	st, err := os.Lstat(p)
	return err == nil && st.Mode().IsRegular()
}

// SidecarTargets 算随行文件落位后的目标路径。
//
// 歌词跟着歌走：基名与音频目标一致，只换扩展名（.lrc）。
// 封面跟着专辑目录走：保持原文件名，整张专辑共用一张。
func SidecarTargets(dst string, lyric, cover string) (lyricDst, coverDst string) {
	if lyric != "" {
		lyricDst = filepath.Join(filepath.Dir(dst),
			strings.TrimSuffix(filepath.Base(dst), filepath.Ext(dst))+filepath.Ext(lyric))
	}
	if cover != "" {
		coverDst = filepath.Join(filepath.Dir(dst), filepath.Base(cover))
	}
	return lyricDst, coverDst
}
