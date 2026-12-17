package jobs

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestIngestIntegrityIssuePayload(t *testing.T) {
	issue := IngestIntegrityIssue{
		API:    "integrity_verify_failed",
		Code:   "integrity_duration_mismatch",
		Params: core.Obj{"declared": "3.000", "actual": "1.500"},
		Text:   "文件头声明 3.000 秒，实际只解码到 1.500 秒",
	}
	p := issue.Payload()
	if p["detail_code"] != "integrity_duration_mismatch" {
		t.Fatalf("detail_code = %v", p["detail_code"])
	}
	if p["detail"] == "" || p["declared"] != "3.000" || p["actual"] != "1.500" {
		t.Fatalf("payload = %#v", p)
	}
}

func TestEvaluateForIngestDetailBadFileCarriesCode(t *testing.T) {
	f := filepath.Join(t.TempDir(), "not-audio.txt")
	if err := os.WriteFile(f, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	ok, issue, warning := evaluateForIngestDetail("ffmpeg", f)
	if ok || warning != "" {
		t.Fatalf("ok=%v warning=%q", ok, warning)
	}
	if issue.API != "integrity_verify_failed" || issue.Code != "integrity_read_header_failed" {
		t.Fatalf("issue = %#v", issue)
	}
	if issue.Payload()["detail_code"] != "integrity_read_header_failed" {
		t.Fatalf("payload = %#v", issue.Payload())
	}
}
