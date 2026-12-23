package organize

const (
	// probeTargetDir 表示目标路径已被同名目录占用，任何覆盖策略都不能替换。
	probeTargetDir = -1
	// probeTargetUnknown 表示 stat 目标时遇到权限/IO 错误，无法确认是否存在。
	probeTargetUnknown = -2
	// probeTargetParentNotDir 表示目标路径的某一层父路径是普通文件，无法建目录。
	probeTargetParentNotDir = -3
	// conflictCodeTargetStatUnknown 是目标状态无法确认的稳定原因码。
	conflictCodeTargetStatUnknown = "target_stat_unknown"
	// conflictCodeTargetParentNotDir 是目标父路径被普通文件占住的稳定原因码。
	conflictCodeTargetParentNotDir = "target_parent_not_dir"
	// targetUnknownReason 用于预览展示与执行说明，不参与业务判断。
	targetUnknownReason = "无法确认目标路径是否存在（请检查目录读取权限）"
	// targetParentNotDirReason 与 execute.checkTarget 的 ENOTDIR 提示保持一致。
	targetParentNotDirReason = "目标目录位置已有同名文件占住"
)

// applyProbeOutcome 把 probe 的存在/质量结果落到 Item 上；PlanFile 与
// reuseAlbumDir 换目录后的复核共用，保证两处冲突语义一致。
func applyProbeOutcome(it *Item, tq int, overwrite string) {
	it.conflictCode = ""
	switch tq {
	case probeTargetDir:
		it.Conflict = "exists"
		it.TargetQuality = 0
		it.Reason = "目标路径已被同名目录占用"
		it.Verdict = "skip"
	case probeTargetUnknown:
		it.Conflict = "unknown"
		it.Blocked = true
		it.conflictCode = conflictCodeTargetStatUnknown
		it.TargetQuality = 0
		it.Reason = targetUnknownReason
		it.Verdict = ""
	case probeTargetParentNotDir:
		it.Conflict = "unknown"
		it.Blocked = true
		it.conflictCode = conflictCodeTargetParentNotDir
		it.TargetQuality = 0
		it.Reason = targetParentNotDirReason
		it.Verdict = ""
	default:
		it.Conflict = "exists"
		it.TargetQuality = tq
		it.Reason = "目标已存在同名文件"
		it.Verdict = decideOverwrite(overwrite, it.Quality, tq)
	}
}
