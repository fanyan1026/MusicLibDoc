package store

// JSON 实现：保持 2.3.x 的原有行为（整库序列化 + 原子写），
// 既是默认实现的可回退路径，也在 SQLite 打不开时兜底。
// 有了这一层，切换存储就不再是「换代码」，而是「换实现」。

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

type jsonRepo struct {
	path string
}

func (r *jsonRepo) Name() string { return "json" }

func (r *jsonRepo) Load() (core.Obj, error) {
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
	db, perr := parseDBBytes(b)
	if perr != nil {
		return nil, perr
	}
	return db, nil
}

func (r *jsonRepo) Save(prev, next core.Obj) error {
	// JSON 只能整份写；prev 参数保留是为了接口统一（未来可做差量文件）。
	b, err := json.Marshal(next)
	if err != nil {
		return err
	}
	return AtomicWrite(r.path, string(b))
}

// SaveChange 在 JSON 回退模式下把变更应用到当前库副本后整份写盘。
func (r *jsonRepo) SaveChange(prev core.Obj, ch *Change) error {
	next := cloneDB(prev)
	if next == nil {
		next = core.Obj{}
	}
	applyChangeToDB(next, ch)
	b, err := json.Marshal(next)
	if err != nil {
		return err
	}
	return AtomicWrite(r.path, string(b))
}

func (r *jsonRepo) BackupCorrupt() (string, error) {
	corrupt := fmt.Sprintf("%s.corrupt-%d", r.path, time.Now().Unix())
	if err := os.Rename(r.path, corrupt); err != nil {
		return "", err
	}
	return corrupt, nil
}

func (r *jsonRepo) Close() error { return nil }

// parseDBBytes 解析并校验曲库字节。两种实现共用，保证结构校验口径一致。
func parseDBBytes(b []byte) (core.Obj, error) {
	var db core.Obj
	if uerr := json.Unmarshal(b, &db); uerr != nil {
		return nil, fmt.Errorf("%w: %v", ErrRepoCorrupt, uerr)
	}
	if db == nil {
		return nil, fmt.Errorf("%w: 曲库内容为空对象", ErrRepoCorrupt)
	}
	if verr := validateDBShape(db); verr != nil {
		return nil, fmt.Errorf("%w: %v", ErrRepoCorrupt, verr)
	}
	return db, nil
}
