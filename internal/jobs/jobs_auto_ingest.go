package jobs

// 自动入库：下载器把文件丢进「待整理」后，服务端定时扫描这个目录，
// 只把「艺人/专辑/标题识别得出来、目标路径可算、不会覆盖同名文件」的曲目
// 自动放进音乐库；缺标签、路径冲突、来源不稳定的文件一律原地不动。
// 每次只处理一小批，避免 NAS 上突然几千首把磁盘和扫描槽位打满。

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/notify"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

const (
	autoIngestInterval = 60 * time.Second
	autoIngestBatch    = 20
)

var autoIngestOnce sync.Once

// 完整性校验失败的文件按「路径 + 大小 + 修改时间」记忆：文件没变化前
// 不重复跑 ffmpeg；用户补完文件后指纹变化，会自然重试。
var autoIngestIntegrityFailures sync.Map

// stat 失败时拿不到大小/修改时间，用不可能出现的负数指纹表示「路径不可读」。
var ingestStatErrorSig = integrityFailureSig{Size: -1, MTime: -1}

// notifiedFailure 记一次「已通知」的失败及发生时间。
type notifiedFailure struct {
	Sig integrityFailureSig
	At  time.Time
}

// 已通知过的失败指纹：路径冲突、权限不足这类失败每轮都会重试，文件会一直
// 留在待整理。同一个文件版本只通知一次，避免每 60 秒重复推送同一条。
var autoIngestNotifiedFailures sync.Map

// 清理节流：失败记录很少，不需要每分钟都去 stat 一遍。
var ingestNotifiedPruneAt time.Time

func noteIngestFailure(path string, sig integrityFailureSig) bool {
	if prev, ok := autoIngestNotifiedFailures.Load(path); ok {
		if nf, ok := prev.(notifiedFailure); ok && nf.Sig == sig {
			return false
		}
	}
	autoIngestNotifiedFailures.Store(path, notifiedFailure{Sig: sig, At: time.Now()})
	return true
}

// pruneNotifiedFailures 在文件被删除/改动后清掉「已通知」结论，
// 让下一次真实失败仍能通知；最多每小时扫一次。
func pruneNotifiedFailures() {
	now := time.Now()
	if now.Sub(ingestNotifiedPruneAt) < time.Hour {
		return
	}
	ingestNotifiedPruneAt = now
	autoIngestNotifiedFailures.Range(func(k, v any) bool {
		path, ok := k.(string)
		if !ok {
			autoIngestNotifiedFailures.Delete(k)
			return true
		}
		nf, ok := v.(notifiedFailure)
		if !ok {
			autoIngestNotifiedFailures.Delete(path)
			return true
		}
		st, err := os.Stat(path)
		if err != nil {
			// 只有文件真的不在了才遗忘。EACCES/EIO 等仍要保留记录，
			// 否则不可读的文件会每轮被当成「新失败」重复通知。
			if errors.Is(err, fs.ErrNotExist) {
				autoIngestNotifiedFailures.Delete(path)
			}
			return true
		}
		if st.IsDir() || integritySigOf(st.Size(), st.ModTime().Unix()) != nf.Sig {
			autoIngestNotifiedFailures.Delete(path)
		}
		return true
	})
}

// pruneIntegrityFailures 清理已经失效的失败缓存：文件删掉/改名/被补完，
// 或者大小、修改时间变化，都应该丢掉旧结论，下一轮重新判定。
func pruneIntegrityFailures() {
	autoIngestIntegrityFailures.Range(func(k, v any) bool {
		path, ok := k.(string)
		if !ok {
			autoIngestIntegrityFailures.Delete(k)
			return true
		}
		memo, ok := v.(integrityMemo)
		st, err := os.Stat(path)
		if !ok || err != nil || st.IsDir() || memo.Sig != integritySigOf(st.Size(), st.ModTime().Unix()) {
			autoIngestIntegrityFailures.Delete(path)
		}
		return true
	})
}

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
		store.Logf("WARN", "Auto import: failed to read inbox: "+err.Error())
		return
	}
	delay := autoIngestDelay(org)
	deleteSource := true
	if v, ok := org["delete_source"].(bool); ok {
		deleteSource = v
	}
	verifyIntegrity := true
	if v, ok := org["verify_integrity"].(bool); ok {
		verifyIntegrity = v
	}
	ffmpegPath := ""
	if verifyIntegrity {
		p, ferr := resolveFFmpeg(core.Str(org["ffmpeg_path"]))
		if ferr != nil {
			// 开着完整性校验却找不到 ffmpeg 时不能放行：宁可原地等配置，
			// 也不要把可能只写了一半的文件搬进乐库。
			warnFFmpegMissing("自动入库已暂停：完整性校验开启，但" + ferr.Error())
			return
		}
		ffmpegPath = p
	}

	led, err := intake.Default()
	if err != nil {
		store.Logf("WARN", "Auto import: intake ledger unavailable; not moving any files this run: "+err.Error())
		return
	}
	// 用户刚撤销回待整理的文件不能再自动搬一遍，否则「撤销」永远撤不掉。
	reverted := autoIngestReverted(led)

	// 清掉已经删除/改名/被补完的失败缓存，避免 sync.Map 只增不减。
	// 文件还在但大小或修改时间变了，也删除，让下一轮重新校验。
	pruneIntegrityFailures()
	pruneNotifiedFailures()

	placed, skipped, failed := 0, 0, 0
	newFailed := 0
	firstFail := ""
	processed := 0
	integrityChecks := 0
	for _, it := range res.Items {
		if processed >= autoIngestBatch {
			break
		}
		if autoIngestWasReverted(it.Src, reverted) {
			skipped++
			continue
		}
		if !autoIngestReady(it, delay) {
			skipped++
			continue
		}
		if verifyIntegrity {
			st, statErr := os.Stat(it.Src)
			if statErr != nil {
				failed++
				if noteIngestFailure(it.Src, ingestStatErrorSig) {
					newFailed++
					if firstFail == "" {
						firstFail = fileBase(it.Src) + "：" + statErr.Error()
					}
				}
				continue
			}
			sig := integritySigOf(st.Size(), st.ModTime().Unix())
			if prev, ok := autoIngestIntegrityFailures.Load(it.Src); ok {
				if m, ok := prev.(integrityMemo); ok && m.Sig == sig {
					// 上次已经判定不完整/无法判定，文件还是原样：不再重复解码。
					skipped++
					continue
				}
			}
			// 每轮最多真正解码 autoIngestBatch 首。命中上面的失败缓存不计入，
			// 避免坏文件占满预算后把后面的正常文件永久饿住。
			if integrityChecks >= autoIngestBatch {
				break
			}
			integrityChecks++
			status, reason := evaluateIntegrity(ffmpegPath, it.Src)
			if status != integrityOK {
				autoIngestIntegrityFailures.Store(it.Src, integrityMemo{Sig: sig, Status: status, Reason: reason})
				if status == integrityBad {
					failed++
					if firstFail == "" {
						firstFail = fileBase(it.Src) + "：" + reason
					}
					store.Logf("WARN", fmt.Sprintf("Auto import: %s failed the integrity check; left in place: %s", fileBase(it.Src), reason))
				} else {
					skipped++
					store.Logf("WARN", fmt.Sprintf("Auto import: cannot determine integrity for %s; left in place: %s", fileBase(it.Src), reason))
				}
				continue
			}
			autoIngestIntegrityFailures.Delete(it.Src)
		}
		processed++
		st, statErr := os.Stat(it.Src)
		if statErr != nil {
			failed++
			if noteIngestFailure(it.Src, ingestStatErrorSig) {
				newFailed++
				if firstFail == "" {
					firstFail = fileBase(it.Src) + "：" + statErr.Error()
				}
			}
			continue
		}
		failSig := integritySigOf(st.Size(), st.ModTime().Unix())
		out := organize.ExecuteItem(it, organize.ExecOptions{DeleteSource: deleteSource, Root: res.Root})
		switch out.Status {
		case organize.ExecPlaced:
			placed++
			// 已经成功落位，旧的失败记录不再有意义。
			autoIngestNotifiedFailures.Delete(it.Src)
			if _, err := led.Add(intake.Entry{
				Source:    intake.SourceAuto,
				Src:       it.Src,
				Dst:       it.Dst,
				Size:      st.Size(),
				Status:    intake.StatusPlaced,
				Sidecars:  out.Sidecars,
				Note:      "自动入库",
				NoteParts: []intake.NotePart{{Text: "自动入库", Code: "intake_note_auto"}},
			}); err != nil {
				store.Logf("WARN", "Auto import: failed to record the intake (file already placed): "+err.Error())
			}
		case organize.ExecFailed:
			failed++
			if noteIngestFailure(it.Src, failSig) {
				newFailed++
				if firstFail == "" {
					firstFail = filepath.Base(it.Src) + "：" + out.Note
				}
			}
			store.Logf("WARN", fmt.Sprintf("Auto import: %s failed: %s", filepath.Base(it.Src), out.Note))
		default:
			skipped++
		}
	}
	if placed > 0 {
		store.Logf("INFO", fmt.Sprintf("Auto import: placed %d, skipped %d, failed %d", placed, skipped, failed))
	}
	if placed > 0 || newFailed > 0 {
		notify.SendIngestNotification(placed, failed, firstFail)
	}
}

// autoIngestReverted 收集「已被用户撤销」的源路径与撤销时间。
// 文件名/修改时间没有变化时，这些文件不再自动入库：撤销是用户的明确决定。
func autoIngestReverted(led *intake.Ledger) map[string]int64 {
	out := map[string]int64{}
	for _, e := range led.List(0, "", "") {
		if e.Status != intake.StatusReverted || strings.TrimSpace(e.Src) == "" {
			continue
		}
		k := filepath.Clean(e.Src)
		if e.At > out[k] {
			out[k] = e.At
		}
	}
	return out
}

// autoIngestWasReverted 判断文件是否在撤销之后没再变化。
// 用户重新放一份同名但更新的文件进来时，仍允许自动入库。
func autoIngestWasReverted(src string, reverted map[string]int64) bool {
	if len(reverted) == 0 || src == "" {
		return false
	}
	at, ok := reverted[filepath.Clean(src)]
	if !ok {
		return false
	}
	st, err := os.Stat(src)
	if err != nil {
		return false
	}
	return st.ModTime().Unix() <= at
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
