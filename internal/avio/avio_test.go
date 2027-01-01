package avio

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestCommandCarriesExecutableAndArgs(t *testing.T) {
	cmd := Command("ffmpeg", "-v", "error", "-i", "in.flac")
	if len(cmd.Args) != 5 || cmd.Args[0] != "ffmpeg" || cmd.Args[1] != "-v" || cmd.Args[4] != "in.flac" {
		t.Fatalf("命令参数未完整保留：%v", cmd.Args)
	}
}

func TestLookPathRejectsMissingCommand(t *testing.T) {
	if _, err := LookPath("musiclibdoc-definitely-missing-command"); err == nil {
		t.Fatal("不存在的命令应返回错误")
	}
}

func TestTimeoutOutcome(t *testing.T) {
	waitErr := errors.New("exit status 1")
	cases := []struct {
		name    string
		ctxErr  error
		timeout time.Duration
		waitErr error
		want    error
	}{
		{"deadline maps to timeout", context.DeadlineExceeded, time.Second, waitErr, ErrTimeout},
		{"deadline without timeout keeps wait error", context.DeadlineExceeded, 0, waitErr, waitErr},
		{"canceled keeps canceled", context.Canceled, time.Second, context.Canceled, context.Canceled},
		{"no context error keeps wait error", nil, time.Second, waitErr, waitErr},
		{"nil wait error stays nil", nil, time.Second, nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := timeoutOutcome(tc.ctxErr, tc.timeout, tc.waitErr); got != tc.want {
				t.Fatalf("timeoutOutcome() = %v，期望 %v", got, tc.want)
			}
		})
	}
}
