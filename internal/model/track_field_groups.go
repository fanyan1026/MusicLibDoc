package model

// TrackFieldClass 描述 model.Track 导出字段在「扫描合并 / 单曲复检」中的生命周期归属。
// 新增 Track 字段时必须同步在这里归类，track_field_groups_test.go 会用反射强制覆盖。
type TrackFieldClass string

const (
	// TrackFieldFileDerived 文件派生字段：每次扫描/复检按当前文件重新计算，不复制旧值。
	TrackFieldFileDerived TrackFieldClass = "file_derived"
	// TrackFieldState 用户或后台状态字段：人工声明、核对/比对/无损结论、归并展示、
	// 操作戳与 Extra 等，合并/复检时保留，再由 ApplyManual/ApplyVerdict/ApplyCompare 重建派生标记。
	TrackFieldState TrackFieldClass = "state"
	// TrackFieldTaskRuntime 任务运行字段：自动刮削基线、别名迁移前 ID 等，按任务语义继承。
	TrackFieldTaskRuntime TrackFieldClass = "task_runtime"
)

var trackFieldClasses = map[string]TrackFieldClass{
	// 基础文件字段
	"ID": TrackFieldFileDerived, "Path": TrackFieldFileDerived, "Rel": TrackFieldFileDerived,
	"Name": TrackFieldFileDerived, "Title": TrackFieldFileDerived, "Artist": TrackFieldFileDerived,
	"Album": TrackFieldFileDerived,
	// AlbumArtist 是全库扫描按专辑分组重算的归并结果（群星/别名归并等），
	// 单曲复检看不到整张专辑，必须保留旧归并值，因此属于 State 而非 FileDerived。
	"AlbumArtist": TrackFieldState,
	"AlbumID":     TrackFieldState, "ArtistID": TrackFieldState,
	"AlbumDir": TrackFieldFileDerived, "TrackNo": TrackFieldFileDerived, "Disc": TrackFieldFileDerived,
	"Year": TrackFieldFileDerived, "Duration": TrackFieldFileDerived,
	"LrcPath": TrackFieldFileDerived, "LrcName": TrackFieldFileDerived,
	"LrcEncoding": TrackFieldFileDerived, "LrcLines": TrackFieldFileDerived,
	"TagTitle": TrackFieldFileDerived, "TagArtist": TrackFieldFileDerived,
	"TagAlbum": TrackFieldFileDerived, "TagTrack": TrackFieldFileDerived,
	"TagSource": TrackFieldFileDerived, "TagWritable": TrackFieldFileDerived,
	"InlineKey": TrackFieldFileDerived, "Mtime": TrackFieldFileDerived, "Size": TrackFieldFileDerived,
	"Extra": TrackFieldState,

	// Display：目录解析结果随文件路径重算，专辑/歌手归并展示属于后台解析状态
	"AlbumName": TrackFieldState, "AlbumDisplay": TrackFieldState,
	"AlbumArtistTag": TrackFieldState, "AlbumArtistKind": TrackFieldState,
	"AlbumArtistShare": TrackFieldState, "IsSingle": TrackFieldState,
	"ArtistMain": TrackFieldState, "ArtistRaw": TrackFieldState,
	"ArtistFeat": TrackFieldState, "ArtistKind": TrackFieldState,
	"DirArtist": TrackFieldFileDerived, "DirAlbum": TrackFieldFileDerived,
	"DirAlbumRaw": TrackFieldFileDerived, "DiscDir": TrackFieldFileDerived,

	// Scan：扫描/问题/操作戳
	"Sig": TrackFieldFileDerived, "Rules": TrackFieldFileDerived, "Reused": TrackFieldFileDerived,
	"Status": TrackFieldFileDerived, "Issues": TrackFieldFileDerived, "IssueCount": TrackFieldFileDerived,
	"FixedActions": TrackFieldState, "EditedAt": TrackFieldState, "FlagsAt": TrackFieldState,
	"PrevID": TrackFieldTaskRuntime,

	// Review：歌词派生标记与核对/比对结论
	"LrcTrans": TrackFieldState, "LrcFP": TrackFieldFileDerived, "LrcWriteError": TrackFieldFileDerived,
	"LyricReview": TrackFieldState, "LyricReviewCode": TrackFieldState, "LyricReviewParams": TrackFieldState,
	"Compare": TrackFieldState, "Verify": TrackFieldState,

	// ManualFlags：原始声明持久保留，布尔位由 ApplyManual 按当前歌词指纹重建
	"Instrumental": TrackFieldState, "InstrumentalBy": TrackFieldState,
	"Manual": TrackFieldState, "Perfect": TrackFieldState, "PerfectNote": TrackFieldState,
	"ManualState": TrackFieldState, "NotBilingual": TrackFieldState, "NotBilingualNote": TrackFieldState,

	// Auto：自动刮削任务基线
	"AutoSig": TrackFieldTaskRuntime, "AutoAt": TrackFieldTaskRuntime,
	"AutoTry": TrackFieldTaskRuntime, "AutoTrySig": TrackFieldTaskRuntime,

	// Cover：随文件/缓存重算的封面字段
	"CoverEmbeddedPath": TrackFieldFileDerived, "CoverHash": TrackFieldFileDerived,
	"CoverEmbedded": TrackFieldFileDerived,

	// LosslessState：后台无损检测结论
	"Lossless": TrackFieldState,
}

// TrackFieldClassOf 返回 Track 导出字段的生命周期分类；未知字段返回 false。
func TrackFieldClassOf(name string) (TrackFieldClass, bool) {
	c, ok := trackFieldClasses[name]
	return c, ok
}

// TrackFieldClasses 返回字段分类表的只读副本，供测试与文档检查使用。
func TrackFieldClasses() map[string]TrackFieldClass {
	out := make(map[string]TrackFieldClass, len(trackFieldClasses))
	for k, v := range trackFieldClasses {
		out[k] = v
	}
	return out
}
