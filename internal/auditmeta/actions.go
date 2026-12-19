// Package auditmeta 定义操作审计的稳定动作码与中文展示文案。
//
// 审计记录同时保存中文 action 和 action_code：新前端按 action_code 本地化/判断，
// 旧记录没有 action_code 时由 store.ListAudit 按 action 回填，避免历史记录丢失
// 高亮或英文显示。
package auditmeta

import "strings"

// Action 是一个审计动作的中文展示文案和稳定码。
type Action struct {
	Label string
	Code  string
}

var pathActions = map[string]Action{
	"/api/config":           {"保存设置", "config_save"},
	"/api/scan":             {"启动扫描", "scan_start"},
	"/api/fix":              {"启动歌词修复", "fix_lyrics_start"},
	"/api/fix/quick":        {"启动一键修复", "fix_quick_start"},
	"/api/download":         {"启动歌词匹配", "download_lyrics_start"},
	"/api/verify":           {"核对歌词内容", "lyrics_verify"},
	"/api/auto":             {"启动全自动整理", "auto_start"},
	"/api/auto-scrape":      {"检查新增/变更", "auto_scrape_check"},
	"/api/albums/resolve":   {"匹配专辑", "album_match"},
	"/api/album/meta/edit":  {"编辑专辑标签", "album_meta_edit"},
	"/api/album/name":       {"重命名专辑", "album_rename"},
	"/api/lrc/save":         {"保存歌词", "lyrics_save"},
	"/api/lrc/offset":       {"调整歌词偏移", "lyrics_offset"},
	"/api/track/flag":       {"标记曲目", "track_flag"},
	"/api/track/flag-batch": {"标记曲目", "track_flag"},
	"/api/candidates/save":  {"保存匹配候选", "candidate_save"},
	"/api/cache/clear":      {"清理试听缓存", "play_cache_clear"},
	"/api/cover/gc":         {"清理封面缓存", "cover_cache_clear"},
	"/api/dirprobe/refresh": {"全库目录体检", "dirprobe_refresh"},
	"/api/dirprobe/cancel":  {"取消目录体检", "dirprobe_cancel"},
	"/api/notify/test":      {"测试通知", "notify_test"},
	"/api/password":         {"修改登录信息", "account_change"},
	"/api/update":           {"检查/执行更新", "update_check"},
	"/api/job/retry":        {"重试失败项", "job_retry"},
	"/api/job/resume":       {"继续任务", "job_resume"},
}

// 手工写入的审计动作（不经过统一写操作中间件）。
var manualActions = map[string]Action{
	"恢复备份":   {"恢复备份", "config_restore"},
	"恢复损坏配置": {"恢复损坏配置", "config_restore_corrupt"},
	"重试失败项":  {"重试失败项", "job_retry"},
	"继续任务":   {"继续任务", "job_resume"},
	"写操作":    {"写操作", "write_op"},
}

var labelCodes = func() map[string]string {
	m := map[string]string{}
	for _, a := range pathActions {
		m[a.Label] = a.Code
	}
	for label, a := range manualActions {
		m[label] = a.Code
	}
	return m
}()

// ForPath 返回统一写操作中间件使用的动作信息；未知路径保留通用“写操作”。
func ForPath(path string) Action {
	if a, ok := pathActions[path]; ok {
		return a
	}
	return Action{Label: "写操作", Code: "write_op"}
}

// CodeForLabel 把旧审计记录里的中文 action 回填成稳定码。
func CodeForLabel(label string) string {
	return labelCodes[strings.TrimSpace(label)]
}
