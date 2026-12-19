package api

import (
	"github.com/jmceara/fd-airband/internal/testtmp"
	"path/filepath"
	"testing"

	"github.com/jmceara/fd-airband/config"
)

// The settings page's three buttons: Apply (PUT config?persist=0) puts the change in force without writing the file,
// Cancel (POST config/revert) goes back to the file, Save (a plain PUT) writes everything in force.
func TestHTTP_ConfigApplyRevertSave(t *testing.T) {
	r := newRig(t, rigOpts{initial: baseConfig()})
	file := filepath.Join(r.dir, "airband.json")
	var cb configBody
	r.expect("GET", "config", nil, 200).json(t, &cb)
	if cb.Unsaved {
		t.Fatal("a fresh store says unsaved")
	}
	before := cb.Config.Scan.DwellMs

	cb.Config.Scan.DwellMs = before + 100
	cb.Config.ListenPage = config.ListenPage{Columns: 2, Phone: config.PhoneList}
	var applied configBody
	r.expect("PUT", "config?persist=0", cb.Config, 200).json(t, &applied)
	if !applied.Unsaved || r.cfg.Current().Scan.DwellMs != before+100 || r.cfg.Current().ListenPage.Phone != config.PhoneList {
		t.Fatalf("apply: unsaved %v, in force %+v", applied.Unsaved, r.cfg.Current().ListenPage)
	}
	if onDisk, _ := config.Load(file); onDisk != nil && onDisk.Scan.DwellMs == before+100 {
		t.Fatal("Apply wrote the file")
	}

	var back configBody
	r.expect("POST", "config/revert", nil, 200).json(t, &back)
	if back.Unsaved || r.cfg.Current().Scan.DwellMs != before || r.cfg.Current().ListenPage.Columns != 0 {
		t.Fatalf("revert: unsaved %v, dwell %d, listen %+v", back.Unsaved, r.cfg.Current().Scan.DwellMs, r.cfg.Current().ListenPage)
	}

	r.expect("PUT", "config?persist=0", cb.Config, 200)
	var saved configBody
	r.expect("PUT", "config", cb.Config, 200).json(t, &saved)
	onDisk, err := config.Load(file)
	if err != nil || saved.Unsaved || onDisk.Scan.DwellMs != before+100 || onDisk.ListenPage.Columns != 2 {
		t.Fatalf("save: %v, unsaved %v, file %+v", err, saved.Unsaved, onDisk)
	}
	// nothing applied any more: Cancel has nothing to undo
	r.expect("POST", "config/revert", nil, 200).json(t, &back)
	if back.Config.Scan.DwellMs != before+100 {
		t.Fatalf("revert without changes moved the configuration: %d", back.Config.Scan.DwellMs)
	}
}

// An applied change that does not validate changes nothing, and a later saving change keeps what was applied.
func TestConfigStore_ApplyThenUpdateSavesEverything(t *testing.T) {
	path := filepath.Join(testtmp.Dir(t), "airband.json")
	s := NewConfigStore(path, baseConfig(), nil)
	if _, err := s.Apply(func(c *config.Config) error { c.ListenPage.Columns = 5; return nil }); err == nil {
		t.Fatal("columns 5 was applied")
	}
	if s.Unsaved() {
		t.Fatal("a refused Apply left the store unsaved")
	}
	if _, err := s.Apply(func(c *config.Config) error { c.ListenPage.Columns = 3; return nil }); err != nil || !s.Unsaved() {
		t.Fatalf("apply: %v, unsaved %v", err, s.Unsaved())
	}
	if _, err := s.Update(func(c *config.Config) error { c.Scan.DwellMs = 300; return nil }); err != nil {
		t.Fatal(err)
	}
	got, err := config.Load(path)
	if err != nil || got.ListenPage.Columns != 3 || got.Scan.DwellMs != 300 || s.Unsaved() {
		t.Fatalf("after update: %v %+v unsaved %v", err, got, s.Unsaved())
	}
	// an Apply equal to the file is not "unsaved"
	if _, err := s.Apply(func(*config.Config) error { return nil }); err != nil || s.Unsaved() {
		t.Fatalf("no-op apply: %v unsaved %v", err, s.Unsaved())
	}
	if _, err := s.Apply(func(c *config.Config) error { c.ListenPage.Phone = "grid"; return nil }); err == nil {
		t.Fatal("phone layout grid was applied")
	}
}
