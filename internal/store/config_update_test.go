package store

import "testing"

func TestUpdateConfigWithResultReturnsIndependentSavedCopy(t *testing.T) {
	setupConfigDir(t)
	saved, warns, err := UpdateConfigWithResult(func(cfg Obj) error {
		cfg["username"] = "saved"
		return nil
	})
	if err != nil || len(warns) != 0 {
		t.Fatalf("UpdateConfigWithResult error=%v warns=%v", err, warns)
	}
	if saved["username"] != "saved" {
		t.Fatalf("saved username = %v", saved["username"])
	}
	saved["username"] = "mutated"
	if got := LoadConfigSnapshot().Username; got != "saved" {
		t.Fatalf("caller mutation leaked into cache: %q", got)
	}
	if got := LoadConfig()["username"]; got != "saved" {
		t.Fatalf("persisted username = %v", got)
	}
}
