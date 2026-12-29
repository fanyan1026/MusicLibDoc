package notify

import (
	"reflect"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestConfigFromSnapshotMatchesconfigFromMap(t *testing.T) {
	cases := []struct {
		name string
		raw  store.Obj
	}{
		{"empty", store.Obj{}},
		{"partial notify uses domain defaults", store.Obj{
			"notify": store.Obj{"email_host": "smtp.example.com", "email_to": "a@b.c; c@d.e"},
		}},
		{"full", store.Obj{
			"notify": store.Obj{
				"email_enabled": true, "wecom_enabled": true,
				"on_download": true, "on_auto": true, "on_error": true, "on_ingest": true,
				"email_host": "smtp.example.com", "email_port": "587",
				"email_user": "u", "email_pass": "p", "email_from": "a@b.c",
				"email_to": "x@y.z; z@y.z", "email_tls": false,
				"wecom_webhook": "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=k",
			},
			"net": store.Obj{"prefer_ipv4": false, "proxy": " 127.0.0.1:8080 "},
		}},
		{"invalid port falls back", store.Obj{
			"notify": store.Obj{"email_port": "70000", "email_tls": false},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fromMap := configFromMap(tc.raw)
			fromSnap := ConfigFromSnapshot(store.ConfigFromObj(tc.raw))
			if !reflect.DeepEqual(fromMap, fromSnap) {
				t.Fatalf("snapshot mismatch:\nmap:  %+v\nsnap: %+v", fromMap, fromSnap)
			}
		})
	}
}
