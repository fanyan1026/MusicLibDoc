package readmodel

import "encoding/json"

// LibraryRawView 是 /api/library 实际序列化的原始投影包装。它不暴露动态 map
// 导出边界，MarshalJSON 直接编码内部缓存好的 raw；HTTP 只管把 JSON 写出去，
// 不需要为响应再构造整套类型化 AlbumView/ArtistView/TrackView。
type LibraryRawView struct{ raw map[string]any }

// NewLibraryRawView 包装一份只读快照；raw 不复制，调用方遵守只读约定。
func NewLibraryRawView(raw map[string]any) LibraryRawView { return LibraryRawView{raw: raw} }

func (v LibraryRawView) MarshalJSON() ([]byte, error) {
	if v.raw == nil {
		return []byte("null"), nil
	}
	return json.Marshal(v.raw)
}
