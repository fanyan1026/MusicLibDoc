package provider

import (
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

type Obj = map[string]any
type Candidate = core.Candidate

type SearchDiag = searchDiag
type NeteaseArtist = neteaseArtist

// ArtistNormKey 由装配层注入，避免 provider 依赖扫描层的归一化规则。
var ArtistNormKey func(string) string

// ArtistNormKeySafe 在装配层尚未注入（单测或启动早期）时提供兜底，
// 避免 nil 函数调用 panic；独立运行 provider 包也能正常工作。
func ArtistNormKeySafe(s string) string {
	if ArtistNormKey != nil {
		return ArtistNormKey(s)
	}
	return strings.ToLower(strings.TrimSpace(s))
}
