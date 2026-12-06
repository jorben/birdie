// Ported from magpie (https://github.com/yetone/magpie, MIT License,
// Copyright (c) 2026 yetone). See THIRD_PARTY_NOTICES.

package edit

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var errGone = errors.New("the folder PI_CODING_AGENT_DIR names is gone")

// bm_rabbit on Discord: Pi's AgentDir moved and the old one deleted, yet
// setting Pi's model made the old folder again with only models.json and
// settings.json in it. A folder the MissingDir hook refuses is not made
// again; what wrote there hears why. (In magpie the check is appdir.Gone;
// in birdie the caller supplies it.)
func TestWriteNeverMakesANamedFolderAgain(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "piData", ".pi", "agent")
	MissingDir = func(dir string) error {
		if dir == gone || strings.HasPrefix(dir, gone+string(filepath.Separator)) {
			return errGone
		}
		return nil
	}
	defer func() { MissingDir = nil }()
	err := SetJSON(filepath.Join(gone, "models.json"), KV{Path: "providers.birdie.baseUrl", Value: "http://127.0.0.1:3525/v1"})
	if !errors.Is(err, errGone) {
		t.Errorf("writing into the gone folder: %v, want the hook's error", err)
	}
	if _, err := os.Stat(filepath.Dir(gone)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the folder was made again (%v)", err)
	}
	// without the hook it is made as before
	MissingDir = nil
	if err := SetJSON(filepath.Join(gone, "models.json"), KV{Path: "a", Value: 1}); err != nil {
		t.Errorf("without the hook: %v", err)
	}
}
