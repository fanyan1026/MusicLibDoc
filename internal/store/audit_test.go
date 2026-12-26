package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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

// 上一次写入中断留下的无换行半行，不能让下一条合法审计被粘在坏行尾部丢掉。
func TestAuditAppendSeparatesTruncatedTrailingLine(t *testing.T) {
	oldDir := dataDir
	dataDir = t.TempDir()
	defer func() { dataDir = oldDir }()
	if err := os.WriteFile(auditPath(), []byte(`{"action":"半截记录"`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := AppendAudit("保存设置", "config_save", "", "admin", 200, ""); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(auditPath())
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 || !json.Valid([]byte(lines[1])) {
		t.Fatalf("新审计记录应另起一行成为合法 JSON：%q", raw)
	}
	items := ListAudit(10)
	if len(items) != 1 || items[0].Action != "保存设置" {
		t.Fatalf("新审计记录不应被半行吞掉：%#v", items)
	}
}

// 超长单行不能被 Scanner 的 1 MiB 上限截断，也不能连累后面的记录。
func TestAuditListKeepsLongLineAndFollowingEntries(t *testing.T) {
	oldDir := dataDir
	dataDir = t.TempDir()
	defer func() { dataDir = oldDir }()

	longDetail := strings.Repeat("长", 400*1024)
	lines := `{"time":"2026-01-01 00:00:00","action":"第一条","status":200,"detail":"ok"}` + "\n" +
		`{"time":"2026-01-02 00:00:00","action":"超长","status":200,"detail":"` + longDetail + `"}` + "\n" +
		`{"time":"2026-01-03 00:00:00","action":"第三条","status":200,"detail":"ok"}` + "\n"
	if err := os.WriteFile(auditPath(), []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	items := ListAudit(10)
	if len(items) != 3 {
		t.Fatalf("应读出 3 条记录（含超长行），实际 %d", len(items))
	}
	if items[1].Action != "超长" || len(items[1].Detail) != len(longDetail) {
		t.Fatalf("超长记录内容不完整：action=%q len=%d", items[1].Action, len(items[1].Detail))
	}
	if items[0].Action != "第三条" || items[2].Action != "第一条" {
		t.Fatalf("记录顺序异常：%#v", items)
	}
}
