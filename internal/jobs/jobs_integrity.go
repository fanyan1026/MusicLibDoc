package jobs

// 自动入库前的音频完整性校验：
//  1. 解析文件头，拿到格式声明的「应有」时长/样本数/结束标记；
//  2. 用 ffmpeg 完整解码，拿到实际解码到的时长；
//  3. 两者对不上 → 文件不完整；头里没有声明值 → 无法判定，也不自动入库。
//
// 为什么不能只看“文件不再增长”或“能解码”：半截文件同样可能看起来静止、
// 也能正常解码到它自己的末尾；必须和文件头声明的期望值做对照。

import (
	"bytes"
	"context"
	"crypto/md5" // #nosec G501 -- FLAC STREAMINFO 规范固定用 MD5 校验 PCM，不是安全哈希
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/avio"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// integrityDecodeTimeout 是单首完整解码的上限。按 20 倍实时解码估算，
// 3 小时的现场录音也能在 10 分钟内解完；超时视为未通过，文件原地保留。
const integrityDecodeTimeout = 15 * time.Minute

type integrityStatus int

const (
	integrityOK integrityStatus = iota
	integrityBad
	integrityUnknown
)

// resolveFFmpeg 决定用哪个 ffmpeg：
// 1. 用户在设置里显式填写的路径；
// 2. 与试听共用同一套 PATH / 飞牛/常见 NAS 候选位置。
func resolveFFmpeg(configured string) (string, error) {
	if p := strings.TrimSpace(configured); p != "" {
		if _, err := avio.LookPath(p); err != nil {
			return "", fmt.Errorf("设置里的 ffmpeg 路径不可用：%s", p)
		}
		return p, nil
	}
	if p := avio.FindFFmpeg(); p != "" {
		return p, nil
	}
	return "", fmt.Errorf("找不到 ffmpeg（可在设置里填写完整路径）")
}

// decodeAudioDuration 完整解码音频，返回 ffmpeg 实际解到的秒数。
// 退出码非 0（含解码错误、文件截断、超时）都算不完整。
func decodeAudioDuration(ffmpegPath, file string) (float64, error) {
	if strings.TrimSpace(ffmpegPath) == "" {
		return 0, fmt.Errorf("未指定 ffmpeg")
	}
	ctx, cancel := context.WithTimeout(context.Background(), integrityDecodeTimeout)
	defer cancel()

	cmd := avio.CommandContext(ctx, ffmpegPath, // #nosec G204 -- ffmpeg 路径来自管理员配置/PATH，参数固定，不经 shell
		"-nostdin",
		"-hide_banner",
		"-v", "error",
		"-xerror",
		"-err_detect", "crccheck",
		"-threads", "1",
		"-i", file,
		"-vn",
		"-progress", "pipe:1",
		"-f", "null",
		"-",
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return 0, fmt.Errorf("解码超时（超过 %s）", integrityDecodeTimeout)
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		if len(msg) > 500 {
			msg = msg[:500] + "…"
		}
		return 0, fmt.Errorf("%s", msg)
	}
	sec, ok := progressDuration(stdout.Bytes())
	if !ok {
		return 0, fmt.Errorf("解码结束但拿不到实际时长，无法与文件头声明值对比")
	}
	return sec, nil
}

// progressDuration 从 ffmpeg -progress 的 key=value 输出里取实际解码时长。
// 优先用 out_time（HH:MM:SS.ffffff），它没有单位歧义；其次 out_time_us。
// out_time_ms 历史上既有按毫秒也有按微秒实现的版本，不能安全换算，直接忽略。
func progressDuration(out []byte) (float64, bool) {
	var timed float64
	var haveTime bool
	var us int64
	var haveUS bool
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "out_time="):
			if v, ok := parseFFmpegTime(strings.TrimPrefix(line, "out_time=")); ok {
				timed, haveTime = v, true
			}
		case strings.HasPrefix(line, "out_time_us="):
			raw := strings.TrimPrefix(line, "out_time_us=")
			n, err := strconv.ParseInt(raw, 10, 64)
			if err == nil && n >= 0 {
				us, haveUS = n, true
			}
		}
	}
	if haveTime {
		return timed, true
	}
	if haveUS {
		return float64(us) / 1e6, true
	}
	return 0, false
}

// parseFFmpegTime 解析 ffmpeg 的 out_time 值：HH:MM:SS.ffffff，
// 小时位可能超过两位，小数位也可能不是 6 位。
func parseFFmpegTime(raw string) (float64, bool) {
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) != 3 {
		return 0, false
	}
	h, err1 := strconv.ParseInt(parts[0], 10, 64)
	m, err2 := strconv.ParseInt(parts[1], 10, 64)
	s, err3 := strconv.ParseFloat(parts[2], 64)
	if err1 != nil || err2 != nil || err3 != nil || h < 0 || m < 0 || s < 0 {
		return 0, false
	}
	return float64(h)*3600 + float64(m)*60 + s, true
}

type byteCounter int64

func (c *byteCounter) Write(p []byte) (int, error) {
	*c += byteCounter(len(p))
	return len(p), nil
}

// decodeFLACPCM 把 FLAC 解成原始 PCM，边写边算 MD5 和总字节数。
// 这样一次解码同时得到「实际时长」和 FLAC STREAMINFO 里声明的 PCM MD5 对比值，
// 不需要落临时文件，也不会把整首 PCM 读进内存。
func decodeFLACPCM(ffmpegPath, file string, bits, channels, rate int) (float64, string, error) {
	var codec, format string
	var bytesPerSample int
	switch bits {
	case 16:
		codec, format, bytesPerSample = "pcm_s16le", "s16le", 2
	case 24:
		codec, format, bytesPerSample = "pcm_s24le", "s24le", 3
	case 32:
		codec, format, bytesPerSample = "pcm_s32le", "s32le", 4
	default:
		return 0, "", fmt.Errorf("FLAC 位深 %d 暂不支持 PCM MD5 对比", bits)
	}
	if channels <= 0 || rate <= 0 {
		return 0, "", fmt.Errorf("FLAC 头里的声道数/采样率无效")
	}

	ctx, cancel := context.WithTimeout(context.Background(), integrityDecodeTimeout)
	defer cancel()
	cmd := avio.CommandContext(ctx, ffmpegPath, // #nosec G204 -- ffmpeg 路径来自管理员配置/PATH，参数固定，不经 shell
		"-nostdin",
		"-hide_banner",
		"-v", "error",
		"-xerror",
		"-err_detect", "crccheck",
		"-threads", "1",
		"-i", file,
		"-map", "0:a:0",
		"-vn",
		"-c:a", codec,
		"-f", format,
		"pipe:1",
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	h := md5.New() // #nosec G401 -- FLAC STREAMINFO 规范固定使用 MD5，不是安全用途
	var count byteCounter
	cmd.Stdout = io.MultiWriter(h, &count)
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return 0, "", fmt.Errorf("解码超时（超过 %s）", integrityDecodeTimeout)
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		if len(msg) > 500 {
			msg = msg[:500] + "…"
		}
		return 0, "", fmt.Errorf("%s", msg)
	}
	seconds := float64(count) / float64(channels*bytesPerSample*rate)
	return seconds, hex.EncodeToString(h.Sum(nil)), nil
}

type expectedDuration struct {
	Seconds float64
	Known   bool
	Bad     bool
	Reason  string
	// Code/Params 是 Reason 的结构化版本，供接口按 code 本地化。
	Code   string
	Params core.Obj

	// FLAC 专用：STREAMINFO 里声明的原始 PCM MD5，以及解码输出 PCM 需要的参数。
	StreamMD5 string
	Bits      int
	Channels  int
	Rate      int
}

// declaredDuration 读取文件头声明的期望时长。
// 只有头里真的写了总样本数/总时长，才算 Known；按文件大小估算的不算。
func declaredDuration(path string) expectedDuration {
	info, err := media.ReadAudio(path)
	if err != nil {
		return expectedDuration{Bad: true, Reason: "读取文件头失败：" + err.Error(), Code: "integrity_read_header_failed", Params: core.Obj{"detail": err.Error()}}
	}
	ext := strings.ToLower(filepath.Ext(path))

	switch ext {
	case ".ogg", ".oga", ".opus":
		if !oggHasEOS(path) {
			return expectedDuration{Bad: true, Reason: "OGG 缺少结束页（EOS），文件没写完", Code: "integrity_ogg_no_eos"}
		}
	case ".mp3":
		// Xing/Info 头声明的是精确帧数，优先级高于 TLEN：TLEN 只是标签里
		// 写的毫秒数，有些工具会根据旧时长写入过期值，不能反过来覆盖 Xing。
		if info.DurationDeclared && info.Duration > 0 {
			break
		}
		if d, ok := mp3TLen(info); ok {
			return expectedDuration{Seconds: d, Known: true}
		}
		if !info.DurationDeclared {
			return expectedDuration{Reason: "MP3 没有 Xing/Info 帧数，也没有 TLEN 时长", Code: "integrity_mp3_no_header"}
		}
	}

	if info.Duration <= 0 {
		return expectedDuration{Reason: "文件头没有声明可用的时长/总样本数", Code: "integrity_no_declared_duration"}
	}
	return expectedDuration{
		Seconds:   info.Duration,
		Known:     true,
		StreamMD5: info.StreamMD5,
		Bits:      info.Bits,
		Channels:  info.Channels,
		Rate:      info.Rate,
	}
}

func mp3TLen(info *media.AudioInfo) (float64, bool) {
	if info == nil {
		return 0, false
	}
	for k, v := range info.Mp3Text {
		if !strings.EqualFold(strings.TrimSpace(k), "TLEN") {
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err == nil && n > 0 {
			return float64(n) / 1000, true
		}
	}
	return 0, false
}

// VerifyIntegrityForIngest 是严格版：缺 ffmpeg 也视为不通过。
// 生产环境的自动入库在 jobs_auto_ingest.go 里自己解析 ffmpeg 后调用
// evaluateIntegrity（需要先知道可执行文件路径来批量判定），这条只保留给
// 测试和外部复用；不要据此认为自动入库走了这里。
func VerifyIntegrityForIngest(org core.Obj, file string) (bool, string) {
	if !integrityEnabled(org) {
		return true, ""
	}
	ffmpegPath, err := resolveFFmpeg(core.Str(org["ffmpeg_path"]))
	if err != nil {
		return false, "完整性校验开启，但" + err.Error()
	}
	return evaluateForIngest(ffmpegPath, file)
}

// CheckIntegrityForIngest 给手动入库/整张入库复用，并额外返回一条降级警告。
//
// 手动入库是人已经明确点过「入库」的动作。完整性校验开启但机器上确实
// 找不到 ffmpeg 时，不能把整条操作硬挡住：返回 warning，让调用方把文件
// 按用户意愿落位，同时在界面上说明「这次没做完整性校验」。一旦 ffmpeg
// 可用，仍然和自动入库使用同一套严格判定。
func CheckIntegrityForIngest(org core.Obj, file string) (bool, string, string) {
	ok, issue, warning := CheckIntegrityForIngestDetail(org, file)
	if !ok {
		return false, issue.Text, warningText(warning)
	}
	return true, "", warningText(warning)
}

// IngestIntegrityWarning 是可降级继续入库的完整性告警；Text 保留中文兜底。
type IngestIntegrityWarning struct {
	Code   string
	Params core.Obj
	Text   string
}

func warningText(w *IngestIntegrityWarning) string {
	if w == nil {
		return ""
	}
	return w.Text
}

// IngestIntegrityIssue 是入库完整性判定的结构化结果：API 是接口层错误码，
// Code/Params 描述具体原因，Text 是给旧调用方和日志用的中文兜底。
type IngestIntegrityIssue struct {
	API    string
	Code   string
	Params core.Obj
	Text   string
}

// Payload 生成 WriteErrC 的 params：detail 原文 + detail_code + 具体参数。
func (i IngestIntegrityIssue) Payload() core.Obj {
	p := core.Obj{"detail": i.Text}
	for k, v := range i.Params {
		p[k] = v
	}
	if i.Code != "" {
		p["detail_code"] = i.Code
	}
	return p
}

// CheckIntegrityForIngestDetail 与 CheckIntegrityForIngest 判定一致，额外返回
// 结构化原因；手动/整张入库用它给前端稳定 code。
func CheckIntegrityForIngestDetail(org core.Obj, file string) (bool, IngestIntegrityIssue, *IngestIntegrityWarning) {
	if !integrityEnabled(org) {
		return true, IngestIntegrityIssue{}, nil
	}
	ffmpegPath, err := resolveFFmpeg(core.Str(org["ffmpeg_path"]))
	if err != nil {
		detail := err.Error()
		return true, IngestIntegrityIssue{}, &IngestIntegrityWarning{
			Code:   "integrity_ffmpeg_missing",
			Params: core.Obj{"detail": detail},
			Text:   "完整性校验开启，但找不到 ffmpeg，本次无法判定文件是否完整，已按你的确认继续入库：" + detail,
		}
	}
	ok, issue, _ := evaluateForIngestDetail(ffmpegPath, file)
	return ok, issue, nil
}

func integrityEnabled(org core.Obj) bool {
	verify := true
	if v, ok := org["verify_integrity"].(bool); ok {
		verify = v
	}
	return verify
}

func evaluateForIngest(ffmpegPath, file string) (bool, string) {
	ok, issue, _ := evaluateForIngestDetail(ffmpegPath, file)
	if !ok {
		return false, issue.Text
	}
	return true, ""
}

func evaluateForIngestDetail(ffmpegPath, file string) (bool, IngestIntegrityIssue, string) {
	status, issue := evaluateIntegrityDetail(ffmpegPath, file)
	switch status {
	case integrityOK:
		return true, IngestIntegrityIssue{}, ""
	case integrityBad:
		issue.API = "integrity_verify_failed"
		issue.Text = "文件未通过完整性校验，已原地保留：" + issue.Text
		return false, issue, ""
	default:
		issue.API = "integrity_unknown"
		issue.Text = "无法判定文件是否完整，已原地保留：" + issue.Text
		return false, issue, ""
	}
}

// oggHasEOS 读文件末尾最后一个 OggS 页，看 header_type 的 EOS 位。
// 下载到一半的 OGG 通常没有最后一页结束标记。
func oggHasEOS(path string) bool {
	f, err := os.Open(path) // #nosec G304 -- 路径来自待整理目录，调用方已做边界校验
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() < 27 {
		return false
	}
	read := int64(65536)
	if st.Size() < read {
		read = st.Size()
	}
	buf := make([]byte, read)
	if _, err := f.ReadAt(buf, st.Size()-read); err != nil && err != io.EOF {
		return false
	}
	idx := bytes.LastIndex(buf, []byte("OggS"))
	if idx < 0 || idx+6 > len(buf) {
		return false
	}
	return buf[idx+5]&0x04 != 0
}

func integrityTolerance(expected float64) float64 {
	return math.Min(1.0, math.Max(0.25, expected*0.002))
}

// evaluateIntegrity 返回最终判定。只有「头声明值存在且实际解码结果对得上」
// 才返回 OK；残缺返回 Bad；头里没有可对照的声明值返回 Unknown。
func evaluateIntegrity(ffmpegPath, file string) (integrityStatus, string) {
	status, issue := evaluateIntegrityDetail(ffmpegPath, file)
	return status, issue.Text
}

// issueFromExpected 把文件头阶段的说明原样转成结构化原因。
func issueFromExpected(exp expectedDuration) IngestIntegrityIssue {
	code := exp.Code
	if code == "" {
		code = "integrity_no_declared_duration"
	}
	return IngestIntegrityIssue{Code: code, Params: exp.Params, Text: exp.Reason}
}

// evaluateIntegrityDetail 返回最终判定和结构化原因。只有「头声明值存在且实际
// 解码结果对得上」才返回 OK；残缺返回 Bad；头里没有可对照的声明值返回 Unknown。
func evaluateIntegrityDetail(ffmpegPath, file string) (integrityStatus, IngestIntegrityIssue) {
	exp := declaredDuration(file)
	if exp.Bad {
		return integrityBad, issueFromExpected(exp)
	}

	// FLAC 的 STREAMINFO 同时声明了总样本数和原始 PCM 的 MD5：
	// 解码时直接算 PCM MD5 并对比，能查出截断，也能查出采样数据损坏。
	ext := strings.ToLower(filepath.Ext(file))
	if ext == ".flac" && exp.Known && exp.StreamMD5 != "" &&
		(exp.Bits == 16 || exp.Bits == 24 || exp.Bits == 32) {
		actual, md5hex, err := decodeFLACPCM(ffmpegPath, file, exp.Bits, exp.Channels, exp.Rate)
		if err != nil {
			return integrityBad, IngestIntegrityIssue{
				Code: "integrity_decode_failed", Params: core.Obj{"detail": err.Error()},
				Text: "完整解码失败：" + err.Error(),
			}
		}
		if math.Abs(exp.Seconds-actual) > integrityTolerance(exp.Seconds) {
			return integrityBad, IngestIntegrityIssue{
				Code: "integrity_duration_mismatch",
				Params: core.Obj{
					"declared": fmt.Sprintf("%.3f", exp.Seconds),
					"actual":   fmt.Sprintf("%.3f", actual),
				},
				Text: fmt.Sprintf("文件头声明 %.3f 秒, got 只解码到 %.3f 秒", exp.Seconds, actual),
			}
		}
		if !strings.EqualFold(md5hex, exp.StreamMD5) {
			return integrityBad, IngestIntegrityIssue{
				Code: "integrity_md5_mismatch",
				Params: core.Obj{
					"expected": exp.StreamMD5,
					"actual":   md5hex,
				},
				Text: fmt.Sprintf("FLAC 头里的 PCM MD5 是 %s, got 解码得到 %s", exp.StreamMD5, md5hex),
			}
		}
		return integrityOK, IngestIntegrityIssue{}
	}

	actual, err := decodeAudioDuration(ffmpegPath, file)
	if err != nil {
		return integrityBad, IngestIntegrityIssue{
			Code: "integrity_decode_failed", Params: core.Obj{"detail": err.Error()},
			Text: "完整解码失败：" + err.Error(),
		}
	}
	if !exp.Known {
		return integrityUnknown, issueFromExpected(exp)
	}
	if math.Abs(exp.Seconds-actual) > integrityTolerance(exp.Seconds) {
		return integrityBad, IngestIntegrityIssue{
			Code: "integrity_duration_mismatch",
			Params: core.Obj{
				"declared": fmt.Sprintf("%.3f", exp.Seconds),
				"actual":   fmt.Sprintf("%.3f", actual),
			},
			Text: fmt.Sprintf("文件头声明 %.3f 秒, got 只解码到 %.3f 秒", exp.Seconds, actual),
		}
	}
	return integrityOK, IngestIntegrityIssue{}
}

// integrityFailureSig 是「同一个文件、同样的大小和修改时间」的指纹。
// 判定失败/无法判定的文件在没发生变化前不再重复解码，避免每分钟白跑 ffmpeg。
type integrityFailureSig struct {
	Size  int64
	MTime int64
}

func integritySigOf(size int64, mtime int64) integrityFailureSig {
	return integrityFailureSig{Size: size, MTime: mtime}
}

// integrityMemo 记住一次判定及其指纹。
type integrityMemo struct {
	Sig    integrityFailureSig
	Status integrityStatus
	Reason string
}

func fileBase(path string) string { return filepath.Base(path) }

// FFmpeg 缺失是配置问题，自动入库每分钟都会碰到；只每 10 分钟提醒一次，
// 避免日志被同一句话刷满。
var lastFFmpegWarnUnix atomic.Int64

func warnFFmpegMissing(msg string) {
	now := time.Now().Unix()
	for {
		last := lastFFmpegWarnUnix.Load()
		if now-last < 600 {
			return
		}
		if lastFFmpegWarnUnix.CompareAndSwap(last, now) {
			store.Logf("WARN", msg)
			return
		}
	}
}
