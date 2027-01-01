package store

// 曲库仓储子包 internal/store/repo 的门面：对外保留原有类型名、错误变量与
// 函数入口，调用方不感知实现在子包中；仓储对路径/日志/原子写的依赖由这里
// 通过 Hooks 注入，不允许子包反向 import store。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store/repo"
)

func init() {
	repo.Configure(repo.Hooks{
		LibraryPath:       dbPath,
		Logf:              Logf,
		AtomicWrite:       AtomicWrite,
		CorruptBackupName: corruptBackupName,
	})
}

// Repo 是曲库持久层接口，完整定义见 internal/store/repo。
type Repo = repo.Repo

// Change 描述一次写库要落盘的内容。
type Change = repo.Change

// SQLiteOpStats 是一类 SQLite 顶层操作的累计耗时与次数。
type SQLiteOpStats = repo.SQLiteOpStats

// SQLiteStats 汇总曲库读写与分页查询的耗时。
type SQLiteStats = repo.SQLiteStats

// TrackPageQuery 描述曲库列表的筛选与分页参数。
type TrackPageQuery = repo.TrackPageQuery

// LosslessCounts 是全部曲目的无损结论分布。
type LosslessCounts = repo.LosslessCounts

// TrackPageResult 是分页查询结果。
type TrackPageResult = repo.TrackPageResult

// ScanCheckpointTrack 是断点表中的一条已完成曲目。
type ScanCheckpointTrack = repo.ScanCheckpointTrack

var (
	// ErrRepoNotExist 表示曲库尚未初始化（首次启动），调用方应按空库启动。
	ErrRepoNotExist = repo.ErrRepoNotExist
	// ErrRepoCorrupt 表示曲库读到了但解析失败或结构异常，应改名留档并进入写保护。
	ErrRepoCorrupt = repo.ErrRepoCorrupt
	// ErrRepoReadFail 表示 I/O 失败，原文件仍在，不能改名。
	ErrRepoReadFail = repo.ErrRepoReadFail
	// ErrSchemaTooNew 表示 SQLite 库版本高于当前程序支持，必须升级程序而不是降级写入。
	ErrSchemaTooNew = repo.ErrSchemaTooNew
	// ErrCorruptRecoveryIncomplete 表示损坏库恢复被拒绝（扫描不完整）。
	ErrCorruptRecoveryIncomplete = repo.ErrCorruptRecoveryIncomplete
)

// OpenRepo 按显式曲库路径构造当前存储模式的实现；store 主门面仍通过当前
// 数据目录下的 activeRepo 工作，此入口供需要独立打开曲库的装配/测试使用。
func OpenRepo(jsonPath string) Repo { return repo.OpenRepo(jsonPath) }

// ResetRepo 关闭并丢弃当前实现，路径变更（InitPaths / 测试改写路径）后必须调用。
func ResetRepo() { repo.ResetRepo() }

// StoreModeFromEnv 读环境变量：MUSICLIB_STORE=json 时退回单文件 JSON 实现。
func StoreModeFromEnv() string { return repo.StoreModeFromEnv() }

// EnableConnectionReuse 开启 SQLite 连接复用；只在进程启动装配时调用。
func EnableConnectionReuse() { repo.EnableConnectionReuse() }

// SQLiteStatsSnapshot 返回 SQLite 操作耗时快照。
func SQLiteStatsSnapshot() SQLiteStats { return repo.SQLiteStatsSnapshot() }

// DataVersion 返回曲库数据版本号，供派生缓存判断是否需要失效。
func DataVersion() uint64 { return repo.DataVersion() }

// DBCorrupt 供上层判断曲库是否处于损坏保护状态。
func DBCorrupt() bool { return repo.DBCorrupt() }

// DbRead 在读锁内访问曲库；回调里必须用完即走，不能把 lib 或其子 map 留到外面。
func DbRead(fn func(lib *model.Library)) { repo.DbRead(fn) }

// DbChange 在写锁内按显式变更集落盘；失败时内存保持原样。
func DbChange(fn func(lib *model.Library, ch *Change)) error { return repo.DbChange(fn) }

// UpdateTracksChange 是曲目表的显式变更入口。
func UpdateTracksChange(fn func(tracks map[string]model.Track, ch *Change)) error {
	return repo.UpdateTracksChange(fn)
}

// DbTracksChange 在写锁内提供 typed 曲目快照与显式变更集。
func DbTracksChange(fn func(lib *model.Library, tracks []model.Track, ch *Change)) error {
	return repo.DbTracksChange(fn)
}

// DbTracksChangeErr 与 DbTracksChange 相同，但回调返回错误时放弃写入。
func DbTracksChangeErr(fn func(lib *model.Library, tracks []model.Track, ch *Change) error) error {
	return repo.DbTracksChangeErr(fn)
}

// ReplaceDBWithTrackModels 用 typed 曲目列表替换/合并曲库。
func ReplaceDBWithTrackModels(next *model.Library, tracks []model.Track, changedIDs map[string]bool,
	merge func(cur, next *model.Library, ch *Change)) error {
	return repo.ReplaceDBWithTrackModels(next, tracks, changedIDs, merge)
}

// ReplaceDBWithTrackModelsForFullScan 允许在损坏保护下用完整扫描恢复曲库。
func ReplaceDBWithTrackModelsForFullScan(scanComplete bool, next *model.Library, tracks []model.Track, changedIDs map[string]bool,
	merge func(cur, next *model.Library, ch *Change), forceRecovery ...bool) error {
	return repo.ReplaceDBWithTrackModelsForFullScan(scanComplete, next, tracks, changedIDs, merge, forceRecovery...)
}

// ReplaceDBWithTrackModelsMerging 在写库锁内把扫描结果与实时曲库合并。
func ReplaceDBWithTrackModelsMerging(next *model.Library, tracks []model.Track, changedIDs map[string]bool,
	mergeTracks func(cur, next *model.Library) ([]model.Track, error),
	merge func(cur, next *model.Library, ch *Change) error) error {
	return repo.ReplaceDBWithTrackModelsMerging(next, tracks, changedIDs, mergeTracks, merge)
}

// ReplaceDBWithTrackModelsMergingForFullScan 是带损坏恢复的锁内合并版本。
func ReplaceDBWithTrackModelsMergingForFullScan(scanComplete bool, next *model.Library, tracks []model.Track, changedIDs map[string]bool,
	mergeTracks func(cur, next *model.Library) ([]model.Track, error),
	merge func(cur, next *model.Library, ch *Change) error, forceRecovery ...bool) error {
	return repo.ReplaceDBWithTrackModelsMergingForFullScan(scanComplete, next, tracks, changedIDs, mergeTracks, merge, forceRecovery...)
}

// TrackPage 在 SQLite 索引上执行曲目分页查询；JSON 回退模式在内存快照上查询。
func TrackPage(q TrackPageQuery) (TrackPageResult, error) { return repo.TrackPage(q) }

// BeginScanCheckpoint 开始或恢复一次扫描断点。
func BeginScanCheckpoint(fingerprint string, total int) ([]ScanCheckpointTrack, error) {
	return repo.BeginScanCheckpoint(fingerprint, total)
}

// AppendScanCheckpointTracks 批量写入已完成的曲目断点记录。
func AppendScanCheckpointTracks(fingerprint string, items []ScanCheckpointTrack) error {
	return repo.AppendScanCheckpointTracks(fingerprint, items)
}

// ClearScanCheckpoint 删除当前扫描断点。
func ClearScanCheckpoint() error { return repo.ClearScanCheckpoint() }

// RepairLibraryDB 修复当前数据目录下的 SQLite 曲库坏行，返回备份路径与删除行数。
func RepairLibraryDB() (string, int, error) {
	return repo.RepairSQLite(dbPath())
}
