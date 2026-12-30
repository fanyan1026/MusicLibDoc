package jobs

import (
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 改名之后账本要跟着走。
//
// 人和自动流程都可能改名：自动流程我拦在整理落位的文件上（路径是整理定的），
// 但人工修正标签之后改名是正常操作，不能拦——拦了就会让「标签错了却改不了路径」。
// 所以这里不禁止，而是把账本里的旧路径搬到新路径，撤销和「最近入库」继续有效。
func init() {
	fix.PathMoved = func(oldPath, newPath string) {
		led, err := intake.Default()
		if err != nil {
			return
		}
		if _, serr := led.RelocateChecked(oldPath, newPath); serr != nil {
			// 改名已发生，账本没跟上会让撤销找不到原位置；记日志便于事后核对。
			store.Logf("WARN", "Failed to update the intake ledger after rename: "+serr.Error())
		}
	}
	fix.SidecarMoved = func(oldPath, newPath string) {
		led, err := intake.Default()
		if err != nil {
			return
		}
		if _, serr := led.RelocateSidecarChecked(oldPath, newPath); serr != nil {
			store.Logf("WARN", "Failed to update the intake ledger sidecar after rename: "+serr.Error())
		}
	}
}

// organizeOwnedPaths 返回「路径由自动整理决定」的曲目集合。
//
// 为什么要有这层：整理落位时路径是按当时的标签算出来的（`{分类}/{艺人}/{年} - {专辑}/…`）。
// 入库之后的自动刮削如果把专辑或艺人改成了别的值，磁盘上的目录名就和标签脱节了；
// 若这时再执行「按标签重命名」，文件名也会跟着变，整理算出来的路径彻底失效，
// 账本里的 src/dst 关系对不上，撤销也撤不回去。
//
// 所以这批曲目在自动流程里只禁止改名：标签允许写回，但文件名不由自动流程改——
// 自动改名只动文件名不动目录，会让目录和文件名的口径分裂。
// 判断依据是入库账本，而不是用户的开关设置——开关只改「要不要」，
// 边界必须由代码自己划：用户哪天把 tag_write 打开了，也不该把整理好的路径冲掉。
//
// 撤销（status=reverted）的条目自然不在此集合里，文件退回待整理目录后不再受约束。
//
// 归档（status=archived）的条目同样不在集合里，这是有意的：确认满 30 天后账本把记录
// 结案，路径保护随之解除，自动流程可以按标签改名。前提是 30 天足够把标签和落位都处理完；
// 账本超上限时 archived 记录还会先被裁剪，效果等价。若以后要改成「归档后仍受保护」，
// 在这里把 intake.StatusArchived 一并加入白名单即可。
// 第二个返回值是账本读取失败。护栏必须 fail-closed：账本暂时读不出时
// 调用方要跳过自动改名，而不是把「无法判定」当成「都不受保护」。
func organizeOwnedPaths() (map[string]bool, error) {
	led, err := intake.Default()
	if err != nil {
		return nil, err
	}
	var owned map[string]bool
	for _, e := range led.List(0, "", "") {
		// 只认「整理从待整理目录搬来」的记录：placed 表示刚落位，scanned 表示
		// 扫描已确认进库，两者是同一批文件的生命周期推进。
		// 扫描补记的 SourceManual 记录（用户手动投放/存量发现）不在此列：它们
		// 的路径不是整理算出来的，拦自动改名会把「新入库曲目自动改名」整体废掉。
		// SourceAuto 是后台自动入库，路径同样由整理模板算出，必须一起保护。
		if e.Source != intake.SourceInbox && e.Source != intake.SourceAuto {
			continue
		}
		if e.Status != intake.StatusPlaced && e.Status != intake.StatusScanned {
			continue
		}
		p := strings.TrimSpace(e.Dst)
		if p == "" {
			continue
		}
		if owned == nil {
			owned = make(map[string]bool, 8)
		}
		owned[filepath.Clean(p)] = true
	}
	return owned, nil
}

// pathOwned 判断某个曲目记录的路径是否由自动整理落位。
func pathOwned(owned map[string]bool, t model.Track) bool {
	if len(owned) == 0 {
		return false
	}
	p := strings.TrimSpace(t.Path)
	if p == "" {
		return false
	}
	return owned[filepath.Clean(p)]
}
