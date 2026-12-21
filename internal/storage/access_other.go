//go:build !unix && !windows

package storage

import "strings"

// 其它平台不做 errno 判断，只保留字符串兜底。
func isReadOnlyFS(error) bool { return false }

func isOffline(err error) bool { return isOfflineText(err) }

func isOfflineText(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, s := range []string{"host is down", "network is unreachable", "not connected"} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

var errCrossDevice error = errorString("cross-device link")

type errorString string

func (e errorString) Error() string { return string(e) }
