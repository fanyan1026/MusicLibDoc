package core

// ErrKind 把错误按「界面该怎么处理」分成三类，替代前端逐个错误码写分支：
//
//	transient 暂时性失败：忙、租约被占、I/O 抖动、可续作的部分状态，重新执行即可
//	manual    已产生副作用或环境待修：两份文件并存、账本已变、目标已存在、缺依赖、权限不足
//	fatal     请求本身不成立或状态终局：参数缺失、越界、格式不支持、记录已归档、未登录
//
// 分类只影响提示方式与是否给出「重试」，不改变任何既有 code、状态码和文案。
// 未登记的错误码不输出分类，避免用猜测的分类误导界面。
type ErrKind string

const (
	ErrKindTransient ErrKind = "transient"
	ErrKindManual    ErrKind = "manual"
	ErrKindFatal     ErrKind = "fatal"
)

// errKindTable 覆盖所有会作为 HTTP 错误响应发出的码；成功备注（intake_note_*、
// intake_undo_*、scan_done 等）不是错误，不登记。
//
// 归类口径（改表时按这三条判断，不要逐码拍脑袋）：
//  1. 忙 / 租约 / 限流 / 500 的读失败与保存失败 / 重试一次就能好的暂时态（缓存丢失、
//     I/O 抖动）→ transient
//  2. 「已经写了一半，需要人核对」、缺依赖、缺权限、缺资源（没有歌词文件、封面缓存
//     写不进去、缺 ffmpeg）、状态需重扫 → manual
//  3. 请求不成立、未找到、未认证无权限、状态终局 → fatal
//
// 第 2 条与第 3 条容易混：「找不到这条记录 / 路径越界 / 参数缺失」是 fatal（换个请求
// 才有意义）；「文件或依赖不在位、但用户能补上或能重来」是 manual（见第 2 条）。同理
// 「格式不支持写标签」这类能力边界归 manual，它要换工具处理，不是请求写错了。
var errKindTable = map[string]ErrKind{
	// ————————————————— transient：重试即可 —————————————————
	// 并发槽位、租约与限流
	"auto_cycle_busy":               ErrKindTransient,
	"auto_job_busy":                 ErrKindTransient,
	"auto_scrape_busy":              ErrKindTransient,
	"cover_gc_busy":                 ErrKindTransient,
	"cover_gc_lease_expired":        ErrKindTransient,
	"cue_busy":                      ErrKindTransient,
	"download_busy":                 ErrKindTransient,
	"fix_busy":                      ErrKindTransient,
	"login_rate_limited":            ErrKindTransient,
	"lossless_busy":                 ErrKindTransient,
	"manual_write_busy":             ErrKindTransient,
	"manual_write_lease_expired":    ErrKindTransient,
	"organize_busy":                 ErrKindTransient,
	"password_changed_concurrently": ErrKindTransient,
	"region_check_busy":             ErrKindTransient,
	"scan_busy":                     ErrKindTransient,
	"too_many_jobs":                 ErrKindTransient,
	// 读写抖动
	"album_meta_save_failed":      ErrKindTransient,
	"config_read_failed":          ErrKindTransient,
	"config_save_failed":          ErrKindTransient,
	"cover_cache_missing":         ErrKindTransient,
	"cue_dir_read_failed":         ErrKindTransient,
	"intake_confirm_save_failed":  ErrKindTransient,
	"intake_ledger_unavailable":   ErrKindTransient,
	"intake_ledger_update_failed": ErrKindTransient,
	"intake_revert_partial_io":    ErrKindTransient,
	"intake_undo_failed":          ErrKindTransient,
	"lyrics_read_failed":          ErrKindTransient,
	"lyrics_write_failed":         ErrKindTransient,
	"mark_save_failed":            ErrKindTransient,
	"organize_preview_failed":     ErrKindTransient,
	"password_save_failed":        ErrKindTransient,
	"port_write_failed":           ErrKindTransient,
	"regions_save_failed":         ErrKindTransient,
	"spectrum_failed":             ErrKindTransient,
	"target_check_failed":         ErrKindTransient,
	"tracks_query_failed":         ErrKindTransient,
	"unmatch_failed":              ErrKindTransient,
	"internal_error":              ErrKindTransient,

	// ————————————————— manual：副作用已产生或环境待修 —————————————————
	// 已经写了一半，需要人核对
	"intake_ledger_changed":        ErrKindManual,
	"intake_move_ledger_failed":    ErrKindManual,
	"intake_revert_partial":        ErrKindManual,
	"intake_undo_ledger_failed":    ErrKindManual,
	"lyrics_saved_index_failed":    ErrKindManual,
	"revert_needs_confirm":         ErrKindManual,
	"tags_saved_album_meta_failed": ErrKindManual,
	"tags_saved_index_failed":      ErrKindManual,
	// 崩溃恢复的待核对项：只能核对后确认或忽略，重试不能解决，先由人处理
	"intake_path_locked": ErrKindManual,
	// 目标被占用或源文件不见了，需要换位置、清理或重扫
	"audio_not_found":              ErrKindManual,
	"audio_path_stale":             ErrKindManual,
	"audio_path_stale_viewer":      ErrKindManual,
	"intake_source_file_missing":   ErrKindManual,
	"intake_target_exists":         ErrKindManual,
	"intake_target_parent_not_dir": ErrKindManual,
	"organize_cover_exists":        ErrKindManual,
	"organize_lyric_differs":       ErrKindManual,
	"organize_source_missing":      ErrKindManual,
	"source_file_missing":          ErrKindManual,
	"track_lyrics_missing":         ErrKindManual,
	// 环境与权限待修
	"audio_permission_denied":              ErrKindManual,
	"audio_read_denied":                    ErrKindManual,
	"audio_read_denied_viewer":             ErrKindManual,
	"audio_stat_denied":                    ErrKindManual,
	"batch_tag_write_failed":               ErrKindManual,
	"cover_cache_write_failed":             ErrKindManual,
	"cover_gc_db_corrupt":                  ErrKindManual,
	"cover_gc_viewer_denied":               ErrKindFatal,
	"cue_dir_access_denied":                ErrKindFatal,
	"first_setup_config_corrupt":           ErrKindManual,
	"first_setup_config_read_failed":       ErrKindManual,
	"lossless_no_ffmpeg":                   ErrKindManual,
	"music_dir_invalid":                    ErrKindManual,
	"music_dirs_empty":                     ErrKindManual,
	"organize_bad_config":                  ErrKindManual,
	"organize_folder_outside_inbox":        ErrKindFatal,
	"organize_dir_access_denied":           ErrKindManual,
	"organize_inbox_unset":                 ErrKindManual,
	"tag_write_failed":                     ErrKindManual,
	"tags_unsupported_format":              ErrKindManual,
	"file_not_regular":                     ErrKindManual,
	"flag_instrumental_placeholder_failed": ErrKindManual,
	"flag_lyrics_missing":                  ErrKindManual,
	"flag_lyrics_unreadable":               ErrKindManual,
	"play_dsd_ffmpeg_missing":              ErrKindManual,
	"play_wma_ffmpeg_missing":              ErrKindManual,
	"play_transcode_failed":                ErrKindManual,
	"play_probe_unavailable":               ErrKindTransient,
	"play_request_canceled":                ErrKindTransient,

	// ————————————————— fatal：请求不成立或状态终局 —————————————————
	// 参数与路径
	"album_ids_empty":               ErrKindFatal,
	"album_meta_empty":              ErrKindFatal,
	"album_meta_too_long":           ErrKindFatal,
	"cover_invalid_base64":          ErrKindFatal,
	"cover_empty":                   ErrKindFatal,
	"cover_unrecognized":            ErrKindFatal,
	"organize_srcs_missing":         ErrKindFatal,
	"organize_path_not_allowed":     ErrKindFatal,
	"organize_tags_empty":           ErrKindFatal,
	"organize_files_empty":          ErrKindFatal,
	"batch_too_large":               ErrKindFatal,
	"batch_outside_unsorted":        ErrKindFatal,
	"flag_unknown":                  ErrKindFatal,
	"region_artist_invalid":         ErrKindFatal,
	"region_category_invalid":       ErrKindFatal,
	"config_nothing_to_save":        ErrKindFatal,
	"force_recovery_requires_full":  ErrKindFatal,
	"intake_ext_mismatch":           ErrKindFatal,
	"intake_move_fields_missing":    ErrKindFatal,
	"intake_path_not_audio":         ErrKindFatal,
	"intake_path_outside_root":      ErrKindFatal,
	"intake_path_unchanged":         ErrKindFatal,
	"intake_record_id_missing":      ErrKindFatal,
	"intake_review_invalid":         ErrKindFatal,
	"intake_source_outside_roots":   ErrKindFatal,
	"intake_target_outside_roots":   ErrKindFatal,
	"intake_target_root_unset":      ErrKindFatal,
	"invalid_bool_field":            ErrKindFatal,
	"lyrics_offset_infeasible":      ErrKindFatal,
	"lyrics_offset_invalid":         ErrKindFatal,
	"lyrics_offset_no_change":       ErrKindFatal,
	"lyrics_offset_no_timeline":     ErrKindFatal,
	"lyrics_text_empty":             ErrKindFatal,
	"missing_album_id":              ErrKindFatal,
	"missing_dir_path":              ErrKindFatal,
	"missing_id":                    ErrKindFatal,
	"missing_job_id":                ErrKindFatal,
	"missing_src_path":              ErrKindFatal,
	"no_tracks_selected":            ErrKindFatal,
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
	"path_empty":                    ErrKindFatal,
	"path_outside_library":          ErrKindFatal,
	"port_range_invalid":            ErrKindFatal,
	"region_artist_missing":         ErrKindFatal,
	"track_no_path":                 ErrKindFatal,
	"track_path_outside_library":    ErrKindFatal,
	"unsupported_audio_format":      ErrKindFatal,
	"unsupported_mark":              ErrKindFatal,
	// CUE 解析
	"cue_dir_not_found":          ErrKindFatal,
	"cue_dir_outside_library":    ErrKindFatal,
	"cue_dir_resolve_failed":     ErrKindFatal,
	"cue_file_not_found":         ErrKindFatal,
	"cue_inbox_unset":            ErrKindFatal,
	"cue_multi_file_no_split":    ErrKindFatal,
	"cue_not_multi_file":         ErrKindFatal,
	"cue_output_not_absolute":    ErrKindFatal,
	"cue_output_outside_library": ErrKindFatal,
	"cue_parse_failed":           ErrKindFatal,
	"cue_path_missing":           ErrKindFatal,
	"cue_path_outside_library":   ErrKindFatal,
	// 未找到与状态终局
	"album_not_found":            ErrKindFatal,
	"album_not_found_or_empty":   ErrKindFatal,
	"audio_is_directory":         ErrKindFatal,
	"candidate_expired":          ErrKindFatal,
	"directory_empty":            ErrKindFatal,
	"directory_tracks_not_found": ErrKindFatal,
	"first_setup_done":           ErrKindFatal,
	"intake_record_archived":     ErrKindFatal,
	"intake_record_handled":      ErrKindFatal,
	"intake_record_no_source":    ErrKindFatal,
	"intake_record_not_found":    ErrKindFatal,
	"intake_record_revoked":      ErrKindFatal,
	"job_not_found":              ErrKindFatal,
	"region_artist_not_cached":   ErrKindFatal,
	"track_not_found":            ErrKindFatal,
	"track_not_in_library":       ErrKindFatal,
	// 请求方式与协议
	"csrf_rejected":              ErrKindFatal,
	"json_content_type_required": ErrKindFatal,
	"method_get_only":            ErrKindFatal,
	"method_get_post_only":       ErrKindFatal,
	"method_post_only":           ErrKindFatal,
	"probe_requires_post":        ErrKindFatal,
	// 认证与权限
	"auth_required":                    ErrKindFatal,
	"config_restore_admin_only":        ErrKindFatal,
	"config_restore_not_corrupt":       ErrKindFatal,
	"config_restore_unsafe_path":       ErrKindFatal,
	"config_restore_path_not_dir":      ErrKindFatal,
	"config_restore_path_unresolvable": ErrKindFatal,
	"first_setup_required":             ErrKindFatal,
	"login_invalid_credentials":        ErrKindFatal,
	"password_change_required":         ErrKindFatal,
	"password_current_required":        ErrKindFatal,
	"password_current_wrong":           ErrKindFatal,
	"password_first_change_only":       ErrKindFatal,
	"password_nothing_changed":         ErrKindFatal,
	"password_same_as_initial":         ErrKindFatal,
	"pprof_forbidden":                  ErrKindFatal,
	"setup_code_invalid":               ErrKindFatal,
	"viewer_cover_status_denied":       ErrKindFatal,
	"viewer_diag_denied":               ErrKindFatal,
	"viewer_dirprobe_denied":           ErrKindFatal,
	"viewer_forbidden":                 ErrKindFatal,
	"viewer_readonly":                  ErrKindFatal,
	"viewer_report_denied":             ErrKindFatal,
	"viewer_scan_diag_denied":          ErrKindFatal,
	// 曲库与专辑访问
	"album_access_denied": ErrKindFatal,
	"track_access_denied": ErrKindFatal,
}

// ErrKindOf 返回错误码对应的处理分类。第二个返回值为 false 表示该码尚未登记，
// 调用方不要输出分类字段，也不要自行推断。
func ErrKindOf(code string) (ErrKind, bool) {
	kind, ok := errKindTable[code]
	return kind, ok
}
