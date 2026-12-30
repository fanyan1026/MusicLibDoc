package store

import (
	"path/filepath"
	"testing"
)

func TestValidateMusicDirsUpdateRules(t *testing.T) {
	valid := t.TempDir()
	missing := filepath.Join(valid, "not-mounted")
	tests := []struct {
		name    string
		current []string
		next    []string
		code    string
		params  map[string]any
	}{
		{name: "first setup may stay empty", current: nil, next: nil},
		{name: "existing dirs cannot be cleared", current: []string{valid}, next: nil, code: "music_dirs_empty", params: map[string]any{"count": 1}},
		{name: "unchanged offline dir is preserved", current: []string{missing}, next: []string{missing}},
		{name: "unchanged dir with whitespace variant is preserved", current: []string{valid}, next: []string{" " + valid + " "}},
		{name: "new valid dir passes", current: nil, next: []string{valid}},
		{name: "new missing dir is rejected", current: []string{valid}, next: []string{valid, missing}, code: "music_dir_invalid", params: map[string]any{"path": missing}},
		{name: "new relative dir is rejected", current: nil, next: []string{"relative/music"}, code: "music_dir_invalid", params: map[string]any{"path": "relative/music"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateMusicDirsUpdate(tt.current, tt.next)
			if tt.code == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected validation error %q", tt.code)
			}
			if err.Code != tt.code {
				t.Fatalf("code = %q, want %q", err.Code, tt.code)
			}
			for k, want := range tt.params {
				if got := err.Params[k]; got != want {
					t.Fatalf("param %q = %#v, want %#v", k, got, want)
				}
			}
		})
	}
}

func TestConfigRootPolicyForRootsUsesSnapshotWhitelist(t *testing.T) {
	allowed := t.TempDir()
	extraRoot := t.TempDir()
	cfg := ConfigFromObj(Obj{
		"music_dirs":           []any{extraRoot},
		"allowed_symlink_dirs": []any{allowed},
	})
	policy := cfg.RootPolicyForRoots([]string{extraRoot})
	if policy == nil {
		t.Fatal("nil root policy")
	}
	decision := policy.CheckLoose(filepath.Join(extraRoot, "album", "track.flac"))
	if !decision.Allow {
		t.Fatalf("expected path under extra root to be allowed, got %q", decision.Reason)
	}
	if got := len(policy.AllowedSymlinkRoots()); got != 1 {
		t.Fatalf("allowed symlink roots = %d, want 1 from snapshot whitelist", got)
	}
}
