package codec

import (
	"reflect"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// MergeTrack 对 model.Track 做顶层三方合并：base 是任务读取时看到的记录，
// next 是任务处理后准备写入的记录，cur 是当前曲库里最新的记录。
//
// 语义与旧 library.MergeTrackSave 完全一致：
//   - base 或 cur 为 nil（没有读取基线/库中已不存在）直接采用 next 的克隆；
//   - 任务没有改变某字段时保留 cur，任务改变了某字段时采用 next；
//   - Extra 里的未知/扩展字段按顶层键做同样的合并，嵌套值整体替换；
//   - 出现位按位三方合并：base/next 不一致的位跟随 next，其余保留 cur，
//     保持历史空值 key 的往返形状且不覆盖并发写入的其他字段。
func MergeTrack(base *model.Track, next model.Track, cur *model.Track) model.Track {
	if base == nil || cur == nil {
		return next.Clone()
	}
	return mergeTrackTyped(*base, next, *cur)
}

func mergeTrackTyped(base, next, cur model.Track) model.Track {
	curCopy := cur.Clone()
	nextCopy := next.Clone()
	out := curCopy
	vb := reflect.ValueOf(base)
	vn := reflect.ValueOf(nextCopy)
	vo := reflect.ValueOf(&out).Elem()
	mergeTrackFields(vb, vn, vo, true)
	baseBits := base.PresenceBits()
	nextBits := nextCopy.PresenceBits()
	changed := baseBits ^ nextBits
	out.SetPresenceBits((curCopy.PresenceBits() &^ changed) | (nextBits & changed))
	out.Extra = mergeTrackExtra(base.Extra, nextCopy.Extra, curCopy.Extra, next.Extra == nil)
	return out
}

// mergeTrackFields 按字段叶子做三方合并：匿名嵌入的状态分组只是物理归位，
// 不能把整组当成一个值覆盖，否则同一组里并发改动的另一个字段会被 base→next
// 的组级替换抹掉。顶层 Extra 单独按键合并，不进入这里的叶子比较。
func mergeTrackFields(vb, vn, vo reflect.Value, top bool) {
	typ := vb.Type()
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if top && f.Name == "Extra" {
			continue
		}
		if !f.IsExported() {
			continue
		}
		if f.Anonymous && f.Type.Kind() == reflect.Struct {
			mergeTrackFields(vb.Field(i), vn.Field(i), vo.Field(i), false)
			continue
		}
		if !reflect.DeepEqual(vb.Field(i).Interface(), vn.Field(i).Interface()) {
			vo.Field(i).Set(vn.Field(i))
		}
	}
}

func mergeTrackExtra(base, next, cur map[string]any, nextNil bool) map[string]any {
	if base == nil && next == nil && cur == nil {
		return nil
	}
	out := make(map[string]any, len(next)+len(cur))
	for k, v := range next {
		out[k] = v
	}
	for k, cv := range cur {
		bv, inBase := base[k]
		nv, inNext := next[k]
		if inBase && inNext && reflect.DeepEqual(bv, nv) {
			out[k] = cv
			continue
		}
		if inBase && !inNext {
			delete(out, k)
			continue
		}
		if !inBase && !inNext {
			out[k] = cv
			continue
		}
	}
	for k, bv := range base {
		if _, hasCur := cur[k]; hasCur {
			continue
		}
		if nv, hasNext := next[k]; hasNext && reflect.DeepEqual(bv, nv) {
			delete(out, k)
		}
	}
	if len(out) == 0 && nextNil {
		return nil
	}
	return out
}
