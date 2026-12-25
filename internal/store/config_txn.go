package store

// 配置双文件保存事务：config.json 与 config.json.lastgood 需要成对更新。
// 两次单文件原子 rename 之间崩溃会留下「新 config + 旧 lastgood」，这里先用
// 0600 的事务日志把两份内容、SHA-256 与 generation 固定下来，再依次落盘；
// 启动/首次读盘发现事务日志时幂等重放，日志损坏则进入读失败保护状态。

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

const configTxnVersion = 1

type configTxn struct {
	Version        int    `json:"version"`
	Generation     int64  `json:"generation"`
	ConfigSHA256   string `json:"config_sha256"`
	LastgoodSHA256 string `json:"lastgood_sha256"`
	Config         []byte `json:"config"`
	Lastgood       []byte `json:"lastgood"`
}

var configTxnLastGeneration atomic.Int64

func nextConfigTxnGeneration() int64 {
	for {
		now := time.Now().UnixNano()
		prev := configTxnLastGeneration.Load()
		if now <= prev {
			now = prev + 1
		}
		if configTxnLastGeneration.CompareAndSwap(prev, now) {
			return now
		}
	}
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return fmt.Sprintf("%x", sum)
}

func encodeConfigTxn(configB, lastgoodB []byte) ([]byte, error) {
	if len(configB) == 0 || len(lastgoodB) == 0 {
		return nil, fmt.Errorf("配置事务内容为空")
	}
	tx := configTxn{
		Version:        configTxnVersion,
		Generation:     nextConfigTxnGeneration(),
		ConfigSHA256:   sha256Hex(configB),
		LastgoodSHA256: sha256Hex(lastgoodB),
		Config:         configB,
		Lastgood:       lastgoodB,
	}
	return json.Marshal(tx)
}

func writeConfigTxnFile(txnPath string, configB, lastgoodB []byte) error {
	raw, err := encodeConfigTxn(configB, lastgoodB)
	if err != nil {
		return err
	}
	return AtomicWriteMode(txnPath, string(raw), 0o600)
}

func validateConfigTxnPart(name string, data []byte, wantHash string) error {
	if len(data) == 0 {
		return fmt.Errorf("%s 内容为空", name)
	}
	if !strings.EqualFold(sha256Hex(data), wantHash) {
		return fmt.Errorf("%s SHA-256 校验失败", name)
	}
	var parsed Obj
	if err := json.Unmarshal(data, &parsed); err != nil {
		return fmt.Errorf("%s 不是有效 JSON：%w", name, err)
	}
	if len(parsed) == 0 {
		return fmt.Errorf("%s 不是有效的非空配置对象", name)
	}
	return nil
}

func decodeConfigTxn(raw []byte) (configTxn, error) {
	var tx configTxn
	if err := json.Unmarshal(raw, &tx); err != nil {
		return tx, fmt.Errorf("JSON 解析失败：%w", err)
	}
	if tx.Version != configTxnVersion {
		return tx, fmt.Errorf("不支持的事务版本 %d", tx.Version)
	}
	if tx.Generation <= 0 {
		return tx, fmt.Errorf("事务 generation 无效")
	}
	if err := validateConfigTxnPart("config.json", tx.Config, tx.ConfigSHA256); err != nil {
		return tx, err
	}
	if err := validateConfigTxnPart("config.json.lastgood", tx.Lastgood, tx.LastgoodSHA256); err != nil {
		return tx, err
	}
	return tx, nil
}

func removeConfigTxn(txnPath string) error {
	if err := os.Remove(txnPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	syncDirQuiet(filepath.Dir(txnPath))
	return nil
}

// configMatchesCommittedTxn 判断事务日志有效且 config.json 已经是日志里的配置字节。
// 用于区分「配置本身尚未提交」（必须 fail-closed）与「配置已提交、只是快照补写/清理
// 失败」（仍可安全读取当前配置）。
func configMatchesCommittedTxn(path string) bool {
	raw, err := os.ReadFile(path + ".txn") // #nosec G304 -- 固定私有数据目录下的事务文件
	if err != nil {
		return false
	}
	tx, err := decodeConfigTxn(raw)
	if err != nil {
		return false
	}
	cur, err := os.ReadFile(path) // #nosec G304 -- 固定私有数据目录下的配置文件
	if err != nil {
		return false
	}
	return strings.EqualFold(sha256Hex(cur), tx.ConfigSHA256)
}

// replayConfigTxnIfPresent 在首次读盘/启动时处理遗留事务。
// 校验失败或重放失败均返回错误，由调用方进入只读保护状态，不能用半套配置覆盖。
func replayConfigTxnIfPresent(cfgLocked bool) error {
	path := cfgPath()
	txnPath := path + ".txn"
	if _, err := os.Stat(txnPath); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("检查配置事务文件失败：%w", err)
	}
	if !cfgLocked {
		cfgMu.Lock()
		defer cfgMu.Unlock()
	}
	raw, err := os.ReadFile(txnPath) // #nosec G304 -- 固定私有数据目录下的事务文件
	if os.IsNotExist(err) {
		return nil // 等待锁期间保存流程已完成并删除了事务文件
	}
	if err != nil {
		return fmt.Errorf("读取配置事务文件失败：%w", err)
	}
	tx, err := decodeConfigTxn(raw)
	if err != nil {
		return fmt.Errorf("配置事务文件 %s 无效：%w", filepath.Base(txnPath), err)
	}
	if err := AtomicWriteMode(path, string(tx.Config), 0o600); err != nil {
		return fmt.Errorf("重放 config.json 失败：%w", err)
	}
	if err := AtomicWriteMode(path+".lastgood", string(tx.Lastgood), 0o600); err != nil {
		return fmt.Errorf("重放配置快照失败：%w", err)
	}
	if err := removeConfigTxn(txnPath); err != nil {
		return fmt.Errorf("清理配置事务文件失败：%w", err)
	}
	configSnapshotted.Store(true)
	Logf("INFO", fmt.Sprintf("Replayed pending config transaction (generation %d)", tx.Generation))
	return nil
}

func abortConfigTxn(txnPath string) {
	if err := removeConfigTxn(txnPath); err != nil {
		Logf("WARN", "Failed to remove config transaction journal after aborted save: "+err.Error())
	}
}

// commitConfigPair 通过事务日志成对更新 config.json 与 .lastgood。
// 返回 snapshotOK=false 且 err=nil 表示 config 已写入但 lastgood 失败，
// 事务文件保留待下次读盘重放；err!=nil 表示 config 尚未改变。
func commitConfigPair(configPath string, configB, lastgoodB []byte) (bool, error) {
	txnPath := configPath + ".txn"
	if err := writeConfigTxnFile(txnPath, configB, lastgoodB); err != nil {
		return false, err
	}
	if err := AtomicWriteMode(configPath, string(configB), 0o600); err != nil {
		abortConfigTxn(txnPath)
		return false, err
	}
	if err := AtomicWriteMode(configPath+".lastgood", string(lastgoodB), 0o600); err != nil {
		Logf("WARN", "Failed to refresh the valid config snapshot; transaction journal kept for replay: "+err.Error())
		return false, nil
	}
	if err := removeConfigTxn(txnPath); err != nil {
		Logf("WARN", "Config transaction committed but journal cleanup failed; will replay idempotently: "+err.Error())
	}
	return true, nil
}
