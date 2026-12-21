package storage

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
)

// 「能新建、不能删除」的 ACL 目录必须给出可照做的提示：只说「无权写入」会让
// 用户在应用授权里反复重试仍然失败。飞牛官方把删除单独授权，所以按术语指向
// 「删除自身 / 删除子文件夹及文件」或「读写」。
func TestDescribeFSAccessErrorDeleteDenied(t *testing.T) {
	base := &os.PathError{Op: "remove", Path: "/mnt/music/.mld-write-test-1", Err: fs.ErrPermission}
	err := &dirDeleteDeniedError{err: base}
	if !isDeleteDenied(err) {
		t.Fatal("应识别为「能建不能删」")
	}
	if !errors.Is(err, fs.ErrPermission) {
		t.Fatal("包装后必须仍能用 errors.Is 判断根因")
	}
	msg := DescribeFSAccessError(err, "/mnt/music", true)
	for _, want := range []string{"/mnt/music", "删除", "读写"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("提示应包含 %q，实际：%s", want, msg)
		}
	}
	if strings.Contains(msg, "应用账号无权写入") {
		t.Fatalf("「能建不能删」不应复用泛化的无权写入文案：%s", msg)
	}

	// 只读挂载仍走 EROFS 文案，不能被删除提示覆盖。
	ro := &os.PathError{Op: "remove", Path: "/mnt/ro/x", Err: fs.ErrPermission}
	if got := DescribeFSAccessError(ro, "/mnt/ro", true); !strings.Contains(got, "访问权限") {
		t.Fatalf("普通权限错误应保持原提示，实际：%s", got)
	}
}
