package main

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/provider"
)

func TestQQLoginUinFromCookie(t *testing.T) {
	cases := []struct {
		cookie string
		want   string
	}{
		{"uin=123456; qm_keyst=abc", "123456"},
		{"p_uin=o123456; qqmusic_key=abc", "123456"},
		{"p_uin=o0123456; qm_keyst=abc", "0123456"},
		{"qm_keyst=abc", "0"},
		{"uin=oabc; qm_keyst=abc", "0"},
	}
	for _, tc := range cases {
		if got := provider.QqLoginUinFromCookie(tc.cookie); got != tc.want {
			t.Errorf("provider.QqLoginUinFromCookie(%q) = %q, want %q", tc.cookie, got, tc.want)
		}
	}
}

func TestQQMusicKeyCreatedAt(t *testing.T) {
	cases := []struct {
		cookie string
		want   int64
	}{
		{"uin=123456; psrf_musickey_createtime=1795608992; qm_keyst=abc", 1795608992},
		{"psrf_musickey_createtime=abc", 0},
		{"qm_keyst=abc", 0},
	}
	for _, tc := range cases {
		if got := provider.QqMusicKeyCreatedAt(tc.cookie); got != tc.want {
			t.Errorf("provider.QqMusicKeyCreatedAt(%q) = %d, want %d", tc.cookie, got, tc.want)
		}
	}
}

func TestCookieHealthUnset(t *testing.T) {
	if state, _ := provider.NeteaseCookieHealth(Obj{}, "  "); state != "unset" {
		t.Errorf("netease unset state = %q", state)
	}
	if state, _ := provider.QqCookieHealth(Obj{}, ""); state != "unset" {
		t.Errorf("qq unset state = %q", state)
	}
}
