// Package avio 适配 ffmpeg/ffprobe 等外部音视频工具。
package avio

// 音视频外部工具适配层：ffmpeg / ffprobe 的路径发现、命令构造和带超时执行
// 都收在这里。业务层（试听、转码、CUE 切轨、完整性校验）只调用本包，
// 不再各自维护候选路径或直接拼 os/exec。

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
)

// Cmd 是命令类型别名，避免业务包为了声明变量再 import os/exec。
type Cmd = exec.Cmd

// killGrace 是「杀掉进程后再等 Wait 返回」的上限，防止 Wait 无界挂住。
const killGrace = 2 * time.Second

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

// Run 在指定超时内执行命令，只收集 stdout。超时后杀掉进程并返回 timeout。
// 试听探测和转码沿用原有语义：stderr 不参与返回，失败由调用方记日志。
func Run(exe string, timeout time.Duration, args ...string) ([]byte, error) {
	cmd := exec.Command(exe, args...) // #nosec G204 G702 -- exe 只来自固定候选/LookPath，args 为受控音频与缓存路径
	lowerChildPriority(cmd)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-timer.C:
		_ = cmd.Process.Kill()
		// Kill 之后再给 Wait 加一道上限：进程已成僵尸、Windows 句柄异常时 Wait
		// 可能永远不返回，不能让一次超时把调用方永久挂住。
		select {
		case <-done:
		case <-time.After(killGrace):
		}
		return nil, fmt.Errorf("timeout")
	case err := <-done:
		return out.Bytes(), err
	}
}

// Output 执行命令并返回 stdout，支持 ctx 取消。
func Output(ctx context.Context, exe string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, exe, args...) // #nosec G204 -- 同上
	lowerChildPriority(cmd)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return out.Bytes(), err
}

// CombinedOutput 执行命令并返回 stdout+stderr，支持 ctx 取消。
func CombinedOutput(ctx context.Context, exe string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, exe, args...) // #nosec G204 -- 同上
	lowerChildPriority(cmd)
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return out, err
}
