package jobs

// 自动入库：下载器把文件丢进「待整理」后，服务端定时扫描这个目录，
// 只把「艺人/专辑/标题识别得出来、目标路径可算、不会覆盖同名文件」的曲目
// 自动放进音乐库；缺标签、路径冲突、来源不稳定的文件一律原地不动。
// 每次只处理一小批，避免 NAS 上突然几千首把磁盘和扫描槽位打满。

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

const (
	autoIngestInterval = 60 * time.Second
	autoIngestBatch    = 20
)

var autoIngestOnce sync.Once

// StartAutoIngest 启动后台轮询。开关在配置里（organize.auto_ingest），默认关闭。
func StartAutoIngest() {
	autoIngestOnce.Do(func() {
		go func() {
			// 启动后先等一轮，让扫描/登录等初始化完成，不要抢启动时的磁盘。
			timer := time.NewTimer(autoIngestInterval)
			defer timer.Stop()
			for range timer.C {
				runAutoIngestOnce()
				timer.Reset(autoIngestInterval)
			}
		}()
	})
}

func runAutoIngestOnce() {
	cfg := store.LoadConfig()
	org, ok := cfg["organize"].(core.Obj)
	if !ok || !core.Truthy(org["auto_ingest"]) {
		return
	}
	// 与扫描/手动整理共用槽位：正在扫描时这一轮直接跳过，下一分钟再试。
	if !ScanJobBusy.CompareAndSwap(false, true) {
		return
	}
	defer ScanJobBusy.Store(false)

	res, err := organize.Collect(cfg, organize.DefaultLimit)
	if err != nil {
		store.Logf("WARN", "自动入库：读取待整理目录失败："+err.Error())
		return
	}
	delay := autoIngestDelay(org)
	deleteSource := true
	if v, ok := org["delete_source"].(bool); ok {
		deleteSource = v
	}

	led, err := intake.Default()
	if err != nil {
		store.Logf("WARN", "自动入库：入库账本不可用，本轮不搬动任何文件："+err.Error())
		return
	}

	placed, skipped, failed := 0, 0, 0
	processed := 0
	for _, it := range res.Items {
		if processed >= autoIngestBatch {
			break
		}
		if !autoIngestReady(it, delay) {
			skipped++
			continue
		}
		processed++
		st, statErr := os.Stat(it.Src)
		if statErr != nil {
			failed++
			continue
		}
		out := organize.ExecuteItem(it, organize.ExecOptions{DeleteSource: deleteSource, Root: res.Root})
		switch out.Status {
		case organize.ExecPlaced:
			placed++
			if _, err := led.Add(intake.Entry{
				Source:   intake.SourceAuto,
				Src:      it.Src,
				Dst:      it.Dst,
				Size:     st.Size(),
				Status:   intake.StatusPlaced,
				Sidecars: out.Sidecars,
				Note:     "自动入库",
			}); err != nil {
				store.Logf("WARN", "自动入库：记账失败（文件已落位）："+err.Error())
			}
		case organize.ExecFailed:
			failed++
			store.Logf("WARN", fmt.Sprintf("自动入库：%s 失败：%s", filepath.Base(it.Src), out.Note))
		default:
			skipped++
		}
	}
	if placed > 0 {
		store.Logf("INFO", fmt.Sprintf("自动入库：落位 %d 首，跳过 %d，失败 %d", placed, skipped, failed))
	}
}

// autoIngestReady 只放行「无阻塞、无冲突、来源文件已经写完」的条目。
// 标签缺标题/专辑/艺人会被规划层标成 Blocked，这里自然不进库。
func autoIngestReady(it organize.Item, delay time.Duration) bool {
	if it.Blocked || it.Conflict != "" || it.Dst == "" || it.Src == "" {
		return false
	}
	st, err := os.Stat(it.Src)
	if err != nil || st.IsDir() || st.Size() == 0 {
		return false
	}
	if delay > 0 && time.Since(st.ModTime()) < delay {
		return false
	}
	return true
}

func autoIngestDelay(org core.Obj) time.Duration {
	sec := 120
	switch v := org["auto_ingest_delay"].(type) {
	case float64:
		sec = int(v)
	case int:
		sec = v
	case int64:
		sec = int(v)
	}
	if sec < 30 {
		sec = 30
	}
	if sec > 3600 {
		sec = 3600
	}
	return time.Duration(sec) * time.Second
}
