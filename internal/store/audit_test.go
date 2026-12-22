package store

import (
	"encoding/json"
	"os"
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
	// 旧版本没有 action_code：读取时应按中文 action 回填，恢复备份类高亮才不会丢。
	if err := AppendAudit("恢复备份", "", "20260102-120000", "admin", 200, ""); err != nil {
		t.Fatal(err)
	}
	items := ListAudit(10)
	if len(items) != 3 {
		t.Fatalf("审计记录=%d，期望 3", len(items))
	}
	if items[0].Action != "恢复备份" || items[1].Action != "保存设置" || items[2].Action != "恢复备份" {
		t.Fatalf("审计记录未按新到旧返回：%#v", items)
	}
	if items[0].ActionCode != "config_restore" || items[1].ActionCode != "config_save" || items[2].ActionCode != "config_restore" {
		t.Fatalf("审计记录缺少稳定动作码：%#v", items)
	}
	if items[0].Status != 200 || items[0].Target != "20260102-120000" || items[2].Target != "20260101-120000" || items[0].User != "admin" {
		t.Fatalf("审计记录类型化字段不对：%#v", items[0])
	}
	if _, err := filepath.Abs(auditPath()); err != nil {
		t.Fatal(err)
	}
}

func TestAuditEntryPreservesUnknownFieldsInJSON(t *testing.T) {
	oldDir := dataDir
	dataDir = t.TempDir()
	defer func() { dataDir = oldDir }()

	line := `{"time":"2026-01-02 03:04:05","unix":1767294245,"action":"旧动作","action_code":"legacy","target":"x","user":"u","status":200,"detail":"d","legacy_extra":{"k":1}}` + "\n"
	if err := os.WriteFile(auditPath(), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	items := ListAudit(10)
	if len(items) != 1 {
		t.Fatalf("审计记录=%d，期望 1", len(items))
	}
	if items[0].Extra["legacy_extra"] == nil {
		t.Fatalf("未知字段应进入 Extra：%#v", items[0])
	}
	b, err := json.Marshal(items[0])
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got["action"] != "旧动作" || got["legacy_extra"] == nil {
		t.Fatalf("JSON 应原样透传旧记录与未知字段：%s", b)
	}
}
