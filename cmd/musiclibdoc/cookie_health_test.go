package main

import "testing"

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
		if got := qqLoginUinFromCookie(tc.cookie); got != tc.want {
			t.Errorf("qqLoginUinFromCookie(%q) = %q, want %q", tc.cookie, got, tc.want)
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
		if got := qqMusicKeyCreatedAt(tc.cookie); got != tc.want {
			t.Errorf("qqMusicKeyCreatedAt(%q) = %d, want %d", tc.cookie, got, tc.want)
		}
	}
}

func TestCookieHealthUnset(t *testing.T) {
	if state, _ := neteaseCookieHealth(Obj{}, "  "); state != "unset" {
		t.Errorf("netease unset state = %q", state)
	}
	if state, _ := qqCookieHealth(Obj{}, ""); state != "unset" {
		t.Errorf("qq unset state = %q", state)
	}
}
