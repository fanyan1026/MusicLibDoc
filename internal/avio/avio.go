// Package avio 适配 ffmpeg/ffprobe 等外部音视频工具。
package avio

// 音视频外部工具适配层：ffmpeg / ffprobe 的路径发现、命令构造和带超时执行
// 都收在这里。业务层（试听、转码、CUE 切轨、完整性校验）只调用本包，
// 不再各自维护候选路径或直接拼 os/exec。

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
)

// Cmd 是命令类型别名，避免业务包为了声明变量再 import os/exec。
type Cmd = exec.Cmd

// killGrace 是「杀掉进程后再等 Wait 返回」的上限，防止 Wait 无界挂住。
const killGrace = 2 * time.Second

// DefaultMaxOutput 是 Run 默认的 stdout 收集上限（64 MiB）。超过上限会杀掉
// 子进程并返回错误，避免损坏/恶意输入让解码输出无限膨胀。
const DefaultMaxOutput int64 = 64 << 20

var (
	errOutputLimit = errors.New("command output exceeds limit")
	// ErrTimeout 表示单命令超时被杀；调用方可用 errors.Is 区分超时与其它失败。
	ErrTimeout = errors.New("timeout")
)

// cappedBuffer 是有上限的 stdout 收集器；超限时触发回调（杀进程）并返回错误，
// 让 os/exec 的拷贝 goroutine 尽快退出。
type cappedBuffer struct {
	buf      bytes.Buffer
	limit    int64
	exceeded bool
	once     sync.Once
	onLimit  func()
}

func (w *cappedBuffer) Write(p []byte) (int, error) {
	if w.limit > 0 && int64(w.buf.Len())+int64(len(p)) > w.limit {
		w.exceeded = true
		w.once.Do(func() {
			if w.onLimit != nil {
				w.onLimit()
			}
		})
		return 0, errOutputLimit
	}
	return w.buf.Write(p)
}

// runGuard 让超限回调可以安全地 Kill 尚未/已经 Start 的进程。
type runGuard struct {
	mu     sync.Mutex
	proc   *os.Process
	killed bool
}

func (g *runGuard) setProcess(p *os.Process) {
	g.mu.Lock()
	g.proc = p
	killed := g.killed
	g.mu.Unlock()
	if killed && p != nil {
		_ = p.Kill()
	}
}

func (g *runGuard) kill() {
	g.mu.Lock()
	g.killed = true
	p := g.proc
	g.mu.Unlock()
	if p != nil {
		_ = p.Kill()
	}
}

var ffmpegCandidates = []string{
	"/usr/bin/ffmpeg",
	"/usr/local/bin/ffmpeg",
	"/usr/trim/lib/mediasrv/ffmpeg",
	"/usr/trim/bin/ffmpeg",
	"/usr/trim/ffmpeg",
	"/vol1/@appcenter/trim.media/bin/ffmpeg",
	"/var/apps/trim.media/target/bin/ffmpeg",
}

var ffprobeCandidates = []string{
	"/usr/bin/ffprobe",
	"/usr/local/bin/ffprobe",
	"/usr/trim/lib/mediasrv/ffprobe",
	"/usr/trim/bin/ffprobe",
	"/usr/trim/ffprobe",
	"/vol1/@appcenter/trim.media/bin/ffprobe",
	"/var/apps/trim.media/target/bin/ffprobe",
}

// FindFFmpeg 返回可执行的 ffmpeg 绝对路径；找不到时返回空串。
func FindFFmpeg() string {
	return findExecutable(ffmpegCandidates, "ffmpeg", envkeys.MusicLibFFmpeg)
}

// FindFFprobe 返回可执行的 ffprobe 绝对路径；找不到时返回空串。
func FindFFprobe() string {
	return findExecutable(ffprobeCandidates, "ffprobe", envkeys.MusicLibFFprobe)
}

// LookPath 检查一个命令或绝对路径是否可执行。
func LookPath(name string) (string, error) { return exec.LookPath(name) }

func findExecutable(candidates []string, name, envKey string) string {
	// 部署方显式指定时优先使用；路径不可执行或找不到则回退到默认发现顺序。
	if p := envExecutable(envKey); p != "" {
		return p
	}
	if p, err := exec.LookPath(name); err == nil && p != "" {
		return p
	}
	for _, p := range candidates {
		if isExecutableFile(p) {
			return p
		}
	}
	return ""
}

func envExecutable(key string) string {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return ""
	}
	if p, err := exec.LookPath(raw); err == nil && p != "" {
		return p
	}
	if isExecutableFile(raw) {
		return raw
	}
	return ""
}

func isExecutableFile(p string) bool {
	st, err := os.Stat(p) // #nosec G703 -- p 是配置/固定候选的可执行文件路径，只做存在性与可执行位判断
	return err == nil && !st.IsDir() && st.Mode()&0o111 != 0
}

// Command 构造一个不带 context 的命令。
func Command(exe string, args ...string) *Cmd {
	cmd := exec.Command(exe, args...) // #nosec G204 -- exe 由调用方从固定候选/LookPath/配置校验取得
	lowerChildPriority(cmd)
	return cmd
}

// CommandContext 构造一个带 context 的命令，供需要流式读取输出或取消的调用方使用。
func CommandContext(ctx context.Context, exe string, args ...string) *Cmd {
	cmd := exec.CommandContext(ctx, exe, args...) // #nosec G204 -- 同上
	lowerChildPriority(cmd)
	return cmd
}

// Run 在指定超时内执行命令，只收集 stdout（默认最多 DefaultMaxOutput）。
// 超时后杀掉进程并返回 timeout；WaitDelay 保证 Kill 后 Wait 最终收尾，
// 不会留下永久阻塞的 Wait goroutine 或管道。
func Run(exe string, timeout time.Duration, args ...string) ([]byte, error) {
	return RunLimit(exe, timeout, DefaultMaxOutput, args...)
}

// RunLimit 与 Run 相同，但允许调用方按解码估算指定 stdout 字节上限（<=0 表示不限）。
func RunLimit(exe string, timeout time.Duration, maxOutput int64, args ...string) ([]byte, error) {
	return RunLimitContext(context.Background(), exe, timeout, maxOutput, args...)
}

// RunContext 与 Run 相同，但整个命令受 ctx 取消控制（调用方取消/断开时杀掉子进程）。
func RunContext(ctx context.Context, exe string, timeout time.Duration, args ...string) ([]byte, error) {
	return RunLimitContext(ctx, exe, timeout, DefaultMaxOutput, args...)
}

// RunLimitContext 同时支持调用方 ctx 取消与单命令超时；二者触发都会杀掉子进程，
// 取消返回 ctx.Err()，内部超时保持原有的 "timeout" 文案。
func RunLimitContext(parent context.Context, exe string, timeout time.Duration, maxOutput int64, args ...string) ([]byte, error) {
	if parent == nil {
		parent = context.Background()
	}
	if err := parent.Err(); err != nil {
		return nil, err
	}
	ctx := parent
	var cancel context.CancelFunc = func() {}
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(parent, timeout)
	}
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...) // #nosec G204 G702 -- exe 只来自固定候选/LookPath，args 为受控音频与缓存路径
	lowerChildPriority(cmd)
	// context 到期时 Kill 子进程；WaitDelay 在宽限期后关闭管道，保证 Wait 返回。
	cmd.WaitDelay = killGrace
	var guard runGuard
	out := &cappedBuffer{limit: maxOutput, onLimit: guard.kill}
	cmd.Stdout = out
	if err := cmd.Start(); err != nil {
		if parent.Err() != nil {
			return nil, parent.Err()
		}
		return nil, err
	}
	guard.setProcess(cmd.Process)
	err := cmd.Wait()
	if out.exceeded {
		return nil, fmt.Errorf("%w（上限 %d 字节）", errOutputLimit, maxOutput)
	}
	if parent.Err() != nil {
		return nil, parent.Err()
	}
	err = timeoutOutcome(ctx.Err(), timeout, err)
	if errors.Is(err, ErrTimeout) {
		return nil, err
	}
	return out.buf.Bytes(), err
}

// timeoutOutcome 把子进程退出结果映射为最终错误：只有显式设置的超时且 context
// 已到截止时间才判为 ErrTimeout，其余情况保留原退出/取消错误。
func timeoutOutcome(ctxErr error, timeout time.Duration, waitErr error) error {
	if timeout > 0 && ctxErr == context.DeadlineExceeded {
		return ErrTimeout
	}
	return waitErr
}

// Output 执行命令并返回 stdout，支持 ctx 取消，默认最多收集 DefaultMaxOutput。
func Output(ctx context.Context, exe string, args ...string) ([]byte, error) {
	return OutputLimit(ctx, DefaultMaxOutput, exe, args...)
}

// OutputLimit 与 Output 相同，但允许调用方指定 stdout 字节上限（<=0 表示不限）。
func OutputLimit(ctx context.Context, maxOutput int64, exe string, args ...string) ([]byte, error) {
	return runOutputCtx(ctx, maxOutput, false, exe, args...)
}

// CombinedOutput 执行命令并返回 stdout+stderr，支持 ctx 取消，默认最多收集 DefaultMaxOutput。
func CombinedOutput(ctx context.Context, exe string, args ...string) ([]byte, error) {
	return CombinedOutputLimit(ctx, DefaultMaxOutput, exe, args...)
}

// CombinedOutputLimit 与 CombinedOutput 相同，但允许调用方指定输出字节上限（<=0 表示不限）。
func CombinedOutputLimit(ctx context.Context, maxOutput int64, exe string, args ...string) ([]byte, error) {
	return runOutputCtx(ctx, maxOutput, true, exe, args...)
}

func runOutputCtx(ctx context.Context, maxOutput int64, combined bool, exe string, args ...string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, exe, args...) // #nosec G204 -- 同上
	lowerChildPriority(cmd)
	cmd.WaitDelay = killGrace
	var guard runGuard
	out := &cappedBuffer{limit: maxOutput, onLimit: guard.kill}
	cmd.Stdout = out
	if combined {
		cmd.Stderr = out
	}
	if err := cmd.Start(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	guard.setProcess(cmd.Process)
	err := cmd.Wait()
	if out.exceeded {
		return nil, fmt.Errorf("%w（上限 %d 字节）", errOutputLimit, maxOutput)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return out.buf.Bytes(), err
}
