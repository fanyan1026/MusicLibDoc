package media

import (
	"errors"
	"fmt"

	"github.com/fanyan1026/MusicLibDoc/internal/tagio"
)

// audioCodec 收口单一扩展名的读取入口与写入专用钩子。
//
// 通用标签写入与回读校验由 tagio/标准管线统一完成；这里只声明某格式在
// 通用管线前后需要的特殊准备（如 MP3 清旧歌词、M4A 补容器）和库失败时的
// 回退修复器，新增格式先登记到这里，不在管线里继续加格式分支。
type audioCodec struct {
	read          func(path string) (*AudioInfo, error)
	prepareWrite  func(staging string, plan tagPlan) error
	finalizeWrite func(staging string, plan tagPlan) error
	repairWrite   func(path string, plan tagPlan) error
}

var audioCodecs = map[string]audioCodec{
	".flac": {read: ReadFLAC, repairWrite: repairFlacTags},
	".mp3":  {read: ReadMP3, prepareWrite: prepareMP3Staging, finalizeWrite: syncMP3ID3v1, repairWrite: repairMP3Tags},
	".m4a":  {read: ReadM4A, prepareWrite: prepareM4AStaging, repairWrite: repairM4ATags},
	".m4b":  {read: ReadM4A, prepareWrite: prepareM4AStaging, repairWrite: repairM4ATags},
	".mp4":  {read: ReadM4A, prepareWrite: prepareM4AStaging, repairWrite: repairM4ATags},
	".wav":  {read: ReadWAV},
	".ape":  {read: ReadAPE},
	".dsf":  {read: ReadDSF},
	".dff":  {read: ReadDFF},
	".ogg":  {read: ReadOgg},
	".opus": {read: ReadOgg},
	".oga":  {read: ReadOgg},
	".wma":  {read: ReadWMA},
	".asf":  {read: ReadWMA},
}

func codecForExt(ext string) (audioCodec, bool) {
	c, ok := audioCodecs[ext]
	return c, ok
}

func prepareMP3Staging(staging string, plan tagPlan) error {
	if plan.lyrics == nil && !plan.clearLyricLike {
		return nil
	}
	// MP3 歌词：库只清 USLT，不清 SYLT/歌词类 TXXX，先在 staging 上清掉旧歌词帧。
	if err := stripMP3LyricFrames(staging); err != nil {
		return fmt.Errorf("清理 MP3 旧歌词失败: %w", err)
	}
	return nil
}

func prepareM4AStaging(staging string, _ tagPlan) error {
	// M4A 最小/缺 meta 容器：先补标准 udta/meta/ilst 布局，再交给库写标签。
	need, err := needsM4ANormalize(staging)
	if err != nil {
		return fmt.Errorf("检查 M4A 容器失败: %w", err)
	}
	if need {
		if err := normalizeM4AContainer(staging); err != nil {
			return fmt.Errorf("规范化 M4A 容器失败: %w", err)
		}
	}
	return nil
}

func repairFlacTags(path string, plan tagPlan) error {
	// 修复回退把封面交给 UpdateFlacTags/BuildPicture；这里先按正常写入同一口径
	// 规范化，失败直接拒绝，避免非法/无法识别的封面被写成 octet-stream。
	cover := plan.cover
	if len(cover) > 0 {
		normalized, _, err := NormalizeCoverForEmbedding(cover)
		if err != nil {
			return err
		}
		cover = normalized
	}
	return UpdateFlacTags(path, plan.updates, plan.lyrics, plan.clearLyricLike, cover)
}

func repairMP3Tags(path string, plan tagPlan) error {
	for key := range plan.updates {
		switch key {
		case "title", "artist", "album", "albumartist":
		default:
			return fmt.Errorf("库不支持该 MP3 容器，且字段 %q 无法由回退修复写入", key)
		}
	}
	return updateMp3Tags(path, plan.updates, plan.lyrics, plan.clearLyricLike, plan.cover)
}

func repairM4ATags(path string, plan tagPlan) error {
	for key := range plan.updates {
		switch key {
		case "title", "artist", "album", "albumartist":
		default:
			return fmt.Errorf("库不支持该 M4A 容器，且字段 %q 无法由回退修复写入", key)
		}
	}
	return UpdateM4ATags(path, plan.updates, plan.lyrics, plan.clearLyricLike, plan.cover)
}

// repairWrite 调用格式自己的回退修复器；错误语义与原管线保持一致。
func (c audioCodec) repairWriteOrError(path string, plan tagPlan) error {
	if len(plan.clear) > 0 {
		return errors.New("库不支持该容器，且存在显式清空字段，拒绝回退修复")
	}
	if c.repairWrite == nil {
		return fmt.Errorf("库不支持该 %s 容器，且没有可用的回退修复器", plan.format)
	}
	return c.repairWrite(path, plan)
}

// 编译期确认格式能力表里的读扩展名都已在 codec 注册表登记。
func codecCoversCaps(ext string) bool {
	caps := tagio.CapsFor(ext)
	c, ok := codecForExt(ext)
	return !caps.Read || (ok && c.read != nil)
}
