package core

import "testing"

// 分类表必须只含三类合法值，且每个登记项都能被 ErrKindOf 取出。
func TestErrKindTableValuesAreValid(t *testing.T) {
	valid := map[ErrKind]bool{
		ErrKindTransient: true,
		ErrKindManual:    true,
		ErrKindFatal:     true,
	}
	for code, kind := range errKindTable {
		if code == "" {
			t.Fatal("分类表不能登记空错误码")
		}
		if !valid[kind] {
			t.Fatalf("错误码 %q 的分类 %q 不在三类之内", code, kind)
		}
	}
}

func TestErrKindOfKnownCodes(t *testing.T) {
	cases := []struct {
		code string
		want ErrKind
	}{
		// 暂时性：重试即可
		{"manual_write_lease_expired", ErrKindTransient},
		{"intake_revert_partial_io", ErrKindTransient},
		{"intake_ledger_unavailable", ErrKindTransient},
		// 缓存丢了重抽一次就有，文案本身就是「请重试」：分类必须是瞬时
		{"cover_cache_missing", ErrKindTransient},
		// 需人工：副作用已产生
		{"intake_revert_partial", ErrKindManual},
		{"revert_needs_confirm", ErrKindManual},
		{"intake_target_exists", ErrKindManual},
		{"intake_move_ledger_failed", ErrKindManual},
		// 崩溃恢复待核对项只能确认或忽略，重试撤销/改路径永远还是 409，不是瞬时错误
		{"intake_path_locked", ErrKindManual},
		// 致命：请求不成立或状态终局
		{"intake_record_not_found", ErrKindFatal},
		{"intake_path_outside_root", ErrKindFatal},
		{"organize_target_ext_mismatch", ErrKindFatal},
	}
	for _, c := range cases {
		got, ok := ErrKindOf(c.code)
		if !ok {
			t.Fatalf("错误码 %q 应已登记", c.code)
		}
		if got != c.want {
			t.Fatalf("错误码 %q 分类应为 %q，实际 %q", c.code, c.want, got)
		}
	}
}

// 未登记的码必须明确返回 false：上层据此不输出 kind，而不是落进某个默认分类。
func TestErrKindOfUnknownCode(t *testing.T) {
	for _, code := range []string{"", "scan_save_failed", "some_future_code"} {
		if kind, ok := ErrKindOf(code); ok || kind != "" {
			t.Fatalf("未登记的错误码 %q 不应给出分类，实际 %q/%v", code, kind, ok)
		}
	}
}
