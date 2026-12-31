package readmodel

// 只读访客投影的纯函数：路径裁剪、专辑归并键哈希与备注参数递归脱敏。
// 请求是否来自只读访客由 HTTP 层判定后以 viewer 布尔值传入。

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// ViewerDetailParams 给只读访客的错误响应构造不含底层错误与绝对路径的 params。
// 固定只带 detail_code=internal_error，由前端按 detail.<code> 本地化通用说明；
// 模板需要 {detail}/{detail_text} 时由 API 参数适配层用 detail_code 填充。
func ViewerDetailParams(params model.NoteParams) model.NoteParams {
	out := make(model.NoteParams, len(params)+1)
	for k, v := range params {
		// 访客错误详情只能由 detail_code 推导通用文案：调用方原始错误详情
		// （detail/detail_text）和自定义 detail_code 一律剥掉，防止拿入参覆盖成内部错误文本。
		switch k {
		case "detail", "detail_text", "detail_code":
			continue
		}
		out[k] = v
	}
	out["detail_code"] = core.InternalDetailCode
	return out
}

// MaskViewerPaths 返回脱敏后的新对象，不就地修改入参；只做一层浅拷贝，
// 仅改顶层字符串字段。调用方无需依赖「入参一定是副本」来保证缓存视图不被污染。
func MaskViewerPaths(viewer bool, o map[string]any, keys ...string) map[string]any {
	if o == nil {
		return nil
	}
	if !viewer {
		return o
	}
	out := make(map[string]any, len(o))
	for k, v := range o {
		out[k] = v
	}
	for _, k := range keys {
		if s, ok := out[k].(string); ok {
			out[k] = ViewerPath(true, s)
		}
	}
	return out
}

// ViewerPath 对只读访客只保留路径最后一段；管理员/本机登录原样返回。
// 空路径保持为空，避免把 "" 变成 "."。
func ViewerPath(viewer bool, p string) string {
	if p == "" || !viewer {
		return p
	}
	return PathBaseName(p)
}

// ViewerAlbumKey 返回最近入库响应里的专辑归并键：管理员保留完整目录路径，
// 访客只拿不可逆哈希，同一目录的条目仍归到同一组，不同目录即使同名也不碰撞。
func ViewerAlbumKey(viewer bool, key string) string {
	if !viewer {
		return key
	}
	sum := sha256.Sum256([]byte(key))
	return "album-" + hex.EncodeToString(sum[:8])
}

// viewerPathParamKeys 是备注结构化参数里承载文件/目录路径的键。
var viewerPathParamKeys = map[string]bool{
	"path": true, "src": true, "dst": true, "backup": true, "dir": true,
}

// MaskViewerNoteText 把备注自由文本里出现的绝对路径替换成文件名；仅对只读访客。
func MaskViewerNoteText(viewer bool, text string, hints ...string) string {
	if text == "" || !viewer {
		return text
	}
	return MaskNoteText(text, hints...)
}

// MaskViewerParamValue 递归脱敏结构化备注参数；仅对只读访客。
func MaskViewerParamValue(viewer bool, key string, v interface{}, hints ...string) interface{} {
	return maskViewerParamValue(viewer, key, v, hints...)
}

func maskViewerParamValue(viewer bool, key string, v interface{}, hints ...string) interface{} {
	switch t := v.(type) {
	case string:
		if viewerPathParamKeys[key] {
			return ViewerPath(viewer, t)
		}
		return MaskViewerNoteText(viewer, t, hints...)
	case map[string]any:
		return MaskViewerNoteParams(viewer, model.NoteParams(t), hints...)
	case model.NoteParams:
		return MaskViewerNoteParams(viewer, t, hints...)
	case []interface{}:
		out := make([]interface{}, len(t))
		for i, x := range t {
			out[i] = maskViewerParamValue(viewer, key, x, hints...)
		}
		return out
	case []string:
		out := make([]string, len(t))
		for i, x := range t {
			if s, ok := maskViewerParamValue(viewer, key, x, hints...).(string); ok {
				out[i] = s
			} else {
				out[i] = x
			}
		}
		return out
	case []model.NoteParams:
		out := make([]model.NoteParams, len(t))
		for i, x := range t {
			out[i] = MaskViewerNoteParams(viewer, x, hints...)
		}
		return out
	default:
		return v
	}
}

// MaskViewerNoteParams 脱敏结构化备注参数：路径键只留文件名，错误描述里出现的已知路径
// 一并替换为文件名；仅对只读访客。
func MaskViewerNoteParams(viewer bool, params model.NoteParams, hints ...string) model.NoteParams {
	if len(params) == 0 || !viewer {
		return params
	}
	out := make(model.NoteParams, len(params))
	for k, v := range params {
		out[k] = maskViewerParamValue(viewer, k, v, hints...)
	}
	return out
}

// MaskViewerNoteParts 逐段脱敏结构化备注：文本与参数都不向只读访客暴露绝对路径。
func MaskViewerNoteParts(viewer bool, parts []intake.NotePart, hints ...string) []IntakeNotePartView {
	if len(parts) == 0 {
		return nil
	}
	out := make([]IntakeNotePartView, 0, len(parts))
	for _, p := range parts {
		part := IntakeNotePartView{NoteCode: p.Code, Text: MaskViewerNoteText(viewer, p.Text, hints...)}
		if cleaned := MaskViewerNoteParams(viewer, p.Params, hints...); len(cleaned) > 0 {
			part.NoteParams = cleaned
		}
		out = append(out, part)
	}
	return out
}
