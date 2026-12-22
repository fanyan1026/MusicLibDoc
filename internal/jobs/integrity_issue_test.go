package jobs

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
)

func TestIngestIntegrityIssuePayload(t *testing.T) {
	issue := IngestIntegrityIssue{
		API:    "integrity_verify_failed",
		Code:   "integrity_duration_mismatch",
		Params: intake.IntegrityParams{Declared: "3.000", Actual: "1.500"},
		Text:   "文件头声明 3.000 秒，实际只解码到 1.500 秒",
	}
	p := issue.Payload()
	if p.DetailCode != "integrity_duration_mismatch" {
		t.Fatalf("detail_code = %v", p.DetailCode)
	}
	if p.Detail == "" || p.Declared != "3.000" || p.Actual != "1.500" {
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
	if issue.Payload().DetailCode != "integrity_read_header_failed" {
		t.Fatalf("payload = %#v", issue.Payload())
	}
}
