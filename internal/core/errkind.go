package core

// ErrKind 把错误按「界面该怎么处理」分成三类，替代前端逐个错误码写分支：
//
//	transient 暂时性失败：I/O 抖动、写租约被占、可续作的部分状态，重新执行即可
//	manual    已产生副作用：两份文件并存、账本已变、目标已存在，需要人核对或清理
//	fatal     请求本身不成立或状态终局：参数缺失、越界、格式不支持、记录已归档
//
// 分类只影响提示方式与是否给出「重试」，不改变任何既有 code、状态码和文案。
// 未登记的错误码不输出分类，避免用猜测的分类误导界面；按模块逐步补齐。
type ErrKind string

const (
	ErrKindTransient ErrKind = "transient"
	ErrKindManual    ErrKind = "manual"
	ErrKindFatal     ErrKind = "fatal"
)

// errKindTable 目前只覆盖「入库 / 整理 / 专辑元数据」这一族错误码。
// 其余模块（扫描、网络、媒体等）的码保持未登记 = 不输出分类，等各自复核后再补。
var errKindTable = map[string]ErrKind{
	// —— 暂时性：同类操作重试即可恢复 ——
	"manual_write_lease_expired":  ErrKindTransient,
	"intake_ledger_unavailable":   ErrKindTransient,
	"intake_ledger_update_failed": ErrKindTransient,
	"intake_confirm_save_failed":  ErrKindTransient,
	"intake_undo_failed":          ErrKindTransient,
	"intake_revert_partial_io":    ErrKindTransient,
	"intake_path_locked":          ErrKindTransient,
	"target_check_failed":         ErrKindTransient,

	// —— 需人工：副作用已产生，必须核对或清理 ——
	"intake_ledger_changed":        ErrKindManual,
	"intake_revert_partial":        ErrKindManual,
	"revert_needs_confirm":         ErrKindManual,
	"intake_target_exists":         ErrKindManual,
	"intake_target_parent_not_dir": ErrKindManual,
	"intake_source_file_missing":   ErrKindManual,
	"source_file_missing":          ErrKindManual,
	"intake_move_ledger_failed":    ErrKindManual,
	"intake_undo_ledger_failed":    ErrKindManual,
	"tags_saved_index_failed":      ErrKindManual,
	"tags_saved_album_meta_failed": ErrKindManual,

	// —— 致命：请求不成立或状态终局，重试无意义 ——
	"intake_ext_mismatch":           ErrKindFatal,
	"intake_move_fields_missing":    ErrKindFatal,
	"intake_path_not_audio":         ErrKindFatal,
	"intake_path_outside_root":      ErrKindFatal,
	"intake_path_unchanged":         ErrKindFatal,
	"intake_record_id_missing":      ErrKindFatal,
	"intake_record_not_found":       ErrKindFatal,
	"intake_record_archived":        ErrKindFatal,
	"intake_record_handled":         ErrKindFatal,
	"intake_record_revoked":         ErrKindFatal,
	"intake_record_no_source":       ErrKindFatal,
	"intake_review_invalid":         ErrKindFatal,
	"intake_source_outside_roots":   ErrKindFatal,
	"intake_target_outside_roots":   ErrKindFatal,
	"intake_target_root_unset":      ErrKindFatal,
	"organize_same_file":            ErrKindFatal,
	"organize_same_path":            ErrKindFatal,
	"organize_source_is_dir":        ErrKindFatal,
	"organize_source_not_audio":     ErrKindFatal,
	"organize_source_outside_roots": ErrKindFatal,
	"organize_src_dst_missing":      ErrKindFatal,
	"organize_target_ext_mismatch":  ErrKindFatal,
	"organize_target_is_dir":        ErrKindFatal,
	"organize_target_outside_root":  ErrKindFatal,
	"organize_target_root_unset":    ErrKindFatal,
	"album_meta_too_long":           ErrKindFatal,
	"missing_album_id":              ErrKindFatal,
	"album_not_found_or_empty":      ErrKindFatal,
}

// ErrKindOf 返回错误码对应的处理分类。第二个返回值为 false 表示该码尚未登记，
// 调用方不要输出分类字段，也不要自行推断。
func ErrKindOf(code string) (ErrKind, bool) {
	kind, ok := errKindTable[code]
	return kind, ok
}
