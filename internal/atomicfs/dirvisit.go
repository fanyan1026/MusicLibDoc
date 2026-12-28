package atomicfs

import "os"

// DirVisitSet 记录一次目录遍历已进入的目录，供扫描与监听共用。
// 正常路径用操作系统文件标识做 O(1) 查重；读取标识失败时退回 os.SameFile，
// 并与已按 ID 登记的目录交叉比较，避免同一目录因解析结果不同而漏判重复或环。
type DirVisitSet struct {
	ids   map[DirID]os.FileInfo
	infos []os.FileInfo
}

// DirVisit 保存一次判重结果，避免 Check 与 Record 重复读取文件标识。
type DirVisit struct {
	id   DirID
	info os.FileInfo
	byID bool
}

// NewDirVisitSet 创建一次遍历使用的目录去重集合。
func NewDirVisitSet() *DirVisitSet {
	return &DirVisitSet{ids: map[DirID]os.FileInfo{}}
}

// Check 只判断目录是否已进入过，不登记；调用方在目录真正被接受后再 Record。
func (s *DirVisitSet) Check(p string, info os.FileInfo) (DirVisit, bool) {
	if id, ok := DirIDOf(p, info); ok {
		return s.checkWithID(info, id, true)
	}
	return s.checkWithID(info, DirID{}, false)
}

func (s *DirVisitSet) checkWithID(info os.FileInfo, id DirID, hasID bool) (DirVisit, bool) {
	if hasID {
		if _, exists := s.ids[id]; exists {
			return DirVisit{id: id, info: info, byID: true}, true
		}
		for _, v := range s.infos {
			if os.SameFile(info, v) {
				return DirVisit{info: info}, true
			}
		}
		return DirVisit{id: id, info: info, byID: true}, false
	}
	for _, v := range s.ids {
		if os.SameFile(info, v) {
			return DirVisit{info: info}, true
		}
	}
	for _, v := range s.infos {
		if os.SameFile(info, v) {
			return DirVisit{info: info}, true
		}
	}
	return DirVisit{info: info}, false
}

// Record 登记通过筛选、真正进入的目录；ID 成功时只存 ID 路径，失败时保留 info 回退。
func (s *DirVisitSet) Record(v DirVisit) {
	if v.byID {
		s.ids[v.id] = v.info
		return
	}
	s.infos = append(s.infos, v.info)
}
