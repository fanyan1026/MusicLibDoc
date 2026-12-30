package repo

// JSON 实现：保持 2.3.x 的原有行为（整库序列化 + 原子写），
// 既是默认实现的可回退路径，也在 SQLite 打不开时兜底。
// 有了这一层，切换存储就不再是「换代码」，而是「换实现」。

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

type jsonRepo struct {
	path string
}

func (r *jsonRepo) Name() string { return "json" }

func (r *jsonRepo) Load() (*model.Library, error) {
	// NAS 瞬时 I/O 抖动常表现为一次 ReadFile 失败；重试几次再判定损坏，
	// 避免启动瞬间把正常曲库当成坏库而进入写保护。
	var b []byte
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		b, err = os.ReadFile(r.path) // #nosec G304 -- 固定私有数据目录下的曲库路径
		if err == nil || os.IsNotExist(err) {
			break
		}
		if attempt < 2 {
			time.Sleep(250 * time.Millisecond)
		}
	}
	if os.IsNotExist(err) {
		return nil, ErrRepoNotExist
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRepoReadFail, err)
	}
	return parseDBBytes(b)
}

func (r *jsonRepo) Save(_, next *model.Library) error {
	// JSON 只能整份写；prev 参数保留是为了接口统一（未来可做差量文件）。
	if next == nil {
		return fmt.Errorf("新曲库为空，拒绝保存")
	}
	b, err := json.Marshal(codec.Obj(next))
	if err != nil {
		return err
	}
	return writeAtomic(r.path, string(b))
}

// SaveChange 在 JSON 回退模式下把变更应用到当前库副本后整份写盘。
func (r *jsonRepo) SaveChange(base *model.Library, ch *Change) error {
	next := base.Clone()
	if next == nil {
		next = &model.Library{}
	}
	applyChangeToLib(next, ch)
	b, err := json.Marshal(codec.Obj(next))
	if err != nil {
		return err
	}
	return writeAtomic(r.path, string(b))
}

func (r *jsonRepo) BackupCorrupt() (string, error) {
	corrupt := corruptBackupName(r.path)
	if err := atomicfs.RenameRetry(r.path, corrupt); err != nil {
		return "", err
	}
	return corrupt, nil
}

func (r *jsonRepo) Close() error { return nil }

// parseDBBytes 解析并校验曲库字节。两种实现共用，保证结构校验口径一致；
// 校验通过后在唯一入口把 map 转成类型化整库快照。
func parseDBBytes(b []byte) (*model.Library, error) {
	var db map[string]any
	if uerr := json.Unmarshal(b, &db); uerr != nil {
		return nil, fmt.Errorf("%w: %v", ErrRepoCorrupt, uerr)
	}
	if db == nil {
		return nil, fmt.Errorf("%w: 曲库内容为空对象", ErrRepoCorrupt)
	}
	if verr := validateDBShape(db); verr != nil {
		return nil, fmt.Errorf("%w: %v", ErrRepoCorrupt, verr)
	}
	return codec.LibraryFromObj(db), nil
}
