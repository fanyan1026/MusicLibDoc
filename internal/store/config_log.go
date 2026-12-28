package store

// 运行时日志缓冲、轮转与控制台/任务日志入口。

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
)

// 日志改成「攒够再写」。
//
// 旧实现每条日志 open/write/close 一次：正常态写得不多，但任务/异常时
// 密集写入会把数据目录所在磁盘反复唤醒。这里先把行攒在内存，
// 每 15 秒或攒够 8KB 才落一次文件，WARN/ERROR 仍然立即落盘，
// 保证排障时关键行不会卡在缓冲里。
//
// 不长期持有文件句柄：Windows 上句柄不关会让目录删不掉（测试用临时目录
// 会直接报错），而且句柄常驻对减少唤醒没有额外收益——真正省的是写入次数。
var (
	logMu      sync.Mutex
	logBuf     bytes.Buffer
	logFlushAt time.Time
)

const (
	logFlushInterval = 15 * time.Second
	logFlushBytes    = 8 << 10
)

// logMaxBytes 是单个日志文件的上限。超过就轮转成同目录的 .1（只保留一份），
// 与 audit.jsonl 的策略保持一致：否则长跑的 NAS 上日志会无限增长，
// 诊断页每次打开都要整份读进内存。变量形式便于测试调小阈值。
var logMaxBytes int64 = 8 << 20

// rotateLogLocked 在文件超过上限时把它挪到 .1；失败不影响本次写入。
// 调用方必须持有 logMu。
func rotateLogLocked(p string) {
	st, err := os.Stat(p)
	if err != nil || st.Size() < logMaxBytes {
		return
	}
	backup := p + ".1"
	_ = os.Remove(backup)
	if err := atomicfs.RenameRetry(p, backup); err != nil {
		// 挪不动就继续往原文件写，宁可超限也不要丢日志。
		// 这里持有 logMu，不能调 Logf（会自我死锁），直接往缓冲里补一行。
		logBuf.WriteString(fmt.Sprintf("[%s] [WARN] Failed to rotate the runtime log (continuing to append): %s\n",
			time.Now().Format("2006-01-02 15:04:05"), err.Error()))
	}
}

func flushLogLocked() {
	if logBuf.Len() == 0 {
		logFlushAt = time.Now().Add(logFlushInterval)
		return
	}
	p := logPath()
	if p == "" {
		logBuf.Reset()
		return
	}
	rotateLogLocked(p)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600) // #nosec G304 -- logFile 是进程启动时确定的私有数据目录常量
	if err != nil {
		// 写不了就丢掉这批，避免内存里无限堆积；下次照样能写。
		logBuf.Reset()
		return
	}
	_, _ = f.Write(logBuf.Bytes())
	_ = f.Close()
	logBuf.Reset()
	logFlushAt = time.Now().Add(logFlushInterval)
}

// closeLogSink 落盘并清空日志缓冲，供 initPaths（测试切换数据目录）与退出时调用。
func closeLogSink() {
	logMu.Lock()
	defer logMu.Unlock()
	flushLogLocked()
}

// SyncLogs 主动把日志缓冲刷到文件。进程正常结束前调用一次即可。
func SyncLogs() {
	logMu.Lock()
	flushLogLocked()
	logMu.Unlock()
}

func Logf(level, msg string) {
	logLine("", level, msg)
}

// LogfJob 写任务级运行日志，在级别后附带 [job:<id>]。
// 任务 ID 由任务创建时生成，并发或重启后可以凭它把持久日志里的行归回具体任务；
// jobID 为空时保持原来的日志行格式。
func LogfJob(jobID, level, msg string) {
	logLine(strings.TrimSpace(jobID), level, msg)
}

func logLine(jobID, level, msg string) {
	// 级别统一成大写再比较：调用方写 "warn"/"error" 的几处曾因此不走立即刷盘，
	// 进程被强杀时那几行留在缓冲里丢掉，日志页也按级别分不出来。
	level = strings.ToUpper(strings.TrimSpace(level))
	if level == "" {
		level = "INFO"
	}
	ts := time.Now().Format("2006-01-02 15:04:05")
	var line string
	if jobID != "" {
		line = fmt.Sprintf("[%s] [%s] [job:%s] %s\n", ts, level, jobID, msg)
	} else {
		line = fmt.Sprintf("[%s] [%s] %s\n", ts, level, msg)
	}
	logMu.Lock()
	defer logMu.Unlock()
	logBuf.WriteString(line)
	// WARN/ERROR 立刻落盘；其余按时间或缓冲水位批量刷。
	if level == "WARN" || level == "ERROR" || time.Now().After(logFlushAt) || logBuf.Len() >= logFlushBytes {
		flushLogLocked()
	}
}

// RecoverLog 给后台 goroutine 用：捕获 panic 记 ERROR，不让一个异常把整个进程带走。
// onPanic 在记录之后调用（例如无限循环的 goroutine 需要补一次 sleep，避免刚崩完就空转）。
func RecoverLog(what string, onPanic func()) {
	r := recover()
	if r == nil {
		return
	}
	Logf("ERROR", what+"异常退出："+fmt.Sprint(r))
	if onPanic != nil {
		onPanic()
	}
}
