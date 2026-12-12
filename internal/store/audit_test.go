package store

import (
	"path/filepath"
	"testing"
)

func TestAuditAppendAndList(t *testing.T) {
	oldDir := dataDir
	dataDir = t.TempDir()
	defer func() { dataDir = oldDir }()

	if err := AppendAudit("恢复备份", "config_restore", "20260101-120000", "admin", 200, "还原 1，失败 0"); err != nil {
		t.Fatal(err)
	}
	if err := AppendAudit("保存设置", "config_save", "", "admin", 200, ""); err != nil {
		t.Fatal(err)
	}
	items := ListAudit(10)
	if len(items) != 2 {
		t.Fatalf("审计记录=%d，期望 2", len(items))
	}
	if items[0]["action"] != "保存设置" || items[1]["action"] != "恢复备份" {
		t.Fatalf("审计记录未按新到旧返回：%#v", items)
	}
	if items[0]["action_code"] != "config_save" || items[1]["action_code"] != "config_restore" {
		t.Fatalf("审计记录缺少稳定动作码：%#v", items)
	}
	if _, err := filepath.Abs(auditPath()); err != nil {
		t.Fatal(err)
	}
}
