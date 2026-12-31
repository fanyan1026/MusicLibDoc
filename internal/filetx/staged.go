package filetx

import (
	"errors"
	"io"
	"os"
	"path/filepath"
)

// Options 描述一次 staged 写入策略。Mode 为 0 时保留 CreateTemp 默认权限（0600）。
type Options struct {
	Mode           os.FileMode
	ModeBestEffort bool
	TempPattern    string
	NoReplace      bool
	SyncDir        bool
	Verify         func(stagedPath string) error
	Prepare        func(stagedPath, dst string) error
}

// Staged 是一份尚未发布的同目录临时文件。调用方最终必须调用 Publish 或 Abort；
// Abort 幂等，可在 defer 中安全调用。
type Staged struct {
	dst    string
	tmp    string
	f      *os.File
	opts   Options
	closed bool
	done   bool
}

// NewStage 在目标同目录创建唯一临时文件。默认名 .<base>.mldtmp-*，扫描清理据此识别残骸。
func NewStage(dst string, opts Options) (*Staged, error) {
	if dst == "" {
		return nil, errors.New("filetx: empty destination path")
	}
	pattern := opts.TempPattern
	if pattern == "" {
		pattern = "." + stageBaseName(filepath.Base(dst)) + ".mldtmp-*"
	}
	f, err := os.CreateTemp(filepath.Dir(dst), pattern)
	if err != nil {
		return nil, err
	}
	return &Staged{dst: dst, tmp: f.Name(), f: f, opts: opts}, nil
}

// Name 返回临时文件路径。
func (s *Staged) Name() string { return s.tmp }

// Write 把数据写入临时文件；文件已关闭时返回错误，不改变原目标。
func (s *Staged) Write(p []byte) (int, error) {
	if s.closed {
		return 0, errors.New("filetx: staged file already closed")
	}
	return fileOps.write(s.f, p)
}

// Info 在关闭前从已打开的临时文件句柄读取文件身份信息（供调用方在发布后
// 校验/清理时以 os.SameFile 判断目标仍是本次写入的文件，避免按路径二次 Stat）。
func (s *Staged) Info() (os.FileInfo, error) {
	if s.closed {
		return nil, errors.New("filetx: staged file already closed")
	}
	return s.f.Stat()
}

// Chmod 设置临时文件权限；是否忽略失败由调用方决定。
func (s *Staged) Chmod(mode os.FileMode) error {
	if s.closed {
		return errors.New("filetx: staged file already closed")
	}
	return fileOps.chmod(s.f, mode)
}

// Sync 将临时文件内容刷盘。
func (s *Staged) Sync() error {
	if s.closed {
		return errors.New("filetx: staged file already closed")
	}
	return fileOps.sync(s.f)
}

// Close 关闭临时文件句柄；重复关闭视为成功。
func (s *Staged) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	return fileOps.close(s.f)
}

// Publish 依次执行校验、域策略、发布（覆盖或不可覆盖）与可选目录 fsync。
// 需要额外互斥（例如属主对齐与改名必须原子）的调用方应在锁内调用 Publish。
func (s *Staged) Publish() error {
	if !s.closed {
		return errors.New("filetx: staged file must be closed before publish")
	}
	if s.done {
		return errors.New("filetx: staged file already published")
	}
	if s.opts.Verify != nil {
		if err := s.opts.Verify(s.tmp); err != nil {
			return err
		}
	}
	if s.opts.Prepare != nil {
		if err := s.opts.Prepare(s.tmp, s.dst); err != nil {
			return err
		}
	}
	var err error
	if s.opts.NoReplace {
		err = fileOps.renameNoReplace(s.tmp, s.dst)
	} else {
		err = fileOps.renameRetry(s.tmp, s.dst)
	}
	if err != nil {
		return err
	}
	s.done = true
	if s.opts.SyncDir {
		syncDirQuiet(filepath.Dir(s.dst))
	}
	return nil
}

// Adopt 接管一个已经创建好、内容已写完但尚未发布的同目录临时文件：调用方仍可
// 在接管前完成领域专属的 staging 准备，发布阶段统一复用 Verify/Prepare/rename/
// 目录同步与 Abort 清理语义。接管后的 Staged 只允许调用 Publish 或 Abort。
func Adopt(dst, staged string, opts Options) *Staged {
	return &Staged{dst: dst, tmp: staged, opts: opts, closed: true}
}

// Abort 关闭句柄并清理未发布的临时文件；已发布后调用无副作用。
func (s *Staged) Abort() {
	if !s.closed {
		s.closed = true
		_ = fileOps.close(s.f)
	}
	if !s.done && s.tmp != "" {
		_ = fileOps.remove(s.tmp)
		s.tmp = ""
	}
}

// WriteFile 用 staged 写入完整替换目标文件；任何一步失败都清理临时文件且不覆盖原目标。
func WriteFile(dst string, data []byte, opts Options) error {
	return WriteStream(dst, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	}, opts)
}

// WriteStream 用回调把内容流式写入 staged 临时文件，再刷盘、关闭并发布。
// 适合大文件重写：不把整个目标内容攒进内存，失败时同样清理临时文件且不触碰原目标。
func WriteStream(dst string, fn func(io.Writer) error, opts Options) error {
	st, err := NewStage(dst, opts)
	if err != nil {
		return err
	}
	defer st.Abort()
	if err := fn(st); err != nil {
		return err
	}
	if opts.Mode != 0 {
		if err := st.Chmod(opts.Mode); err != nil && !opts.ModeBestEffort {
			return err
		}
	}
	if err := st.Sync(); err != nil {
		return err
	}
	if err := st.Close(); err != nil {
		return err
	}
	return st.Publish()
}
