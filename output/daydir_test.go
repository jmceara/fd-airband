package output

import (
	"github.com/jmceara/fd-airband/internal/testtmp"
	"os"
	"testing"
	"time"

	"github.com/jmceara/fd-airband/config"
)

// A retention sweep that runs between the day directory being made and the
// file being created removes the still empty directory: the recording must be
// written all the same.
func TestRecorder_SweepBeforeCreate_Regression2026(t *testing.T) {
	r, sink := newRec(t, config.FileOut{PerTransmission: true}, RecorderOptions{Guard: &guardFlag{}})
	sweeps := 0
	r.afterMkdir = func() {
		if sweeps++; sweeps == 1 {
			removeEmptyDirs(r.Dir())
		}
	}
	if err := r.Write(frame("twr", t0, 160, true, true, true)); err != nil {
		t.Fatal(err)
	}
	recs := sink.list()
	if sweeps == 0 || len(recs) != 1 || readSamples(t, recs[0].Path) != 160 {
		t.Fatalf("%d sweeps, recordings %+v", sweeps, recs)
	}
}

// The same for IQ snippets, whose tree a recorder's sweep may also cover.
func TestIQSnippets_SweepBeforeWrite_Regression2026(t *testing.T) {
	s := NewIQSnippets(IQSnippetOptions{Dir: testtmp.Dir(t), Guard: &guardFlag{}})
	sweeps := 0
	s.afterMkdir = func() {
		if sweeps++; sweeps == 1 {
			removeEmptyDirs(s.Dir())
		}
	}
	path, err := s.writeFile(&iqCapture{ch: "twr", rate: 16000, start: t0.Add(time.Second), data: make([]int16, 32)})
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path); sweeps == 0 || err != nil || fi.Size() != 64 {
		t.Fatalf("%d sweeps, file %v err %v", sweeps, fi, err)
	}
}

// inDayDir gives up when the directory keeps disappearing, and does not repeat
// other errors.
func TestInDayDir_Bounded(t *testing.T) {
	dir := testtmp.Dir(t)
	for _, c := range []struct {
		err   error
		tries int
	}{{os.ErrNotExist, dayDirAttempts}, {os.ErrPermission, 1}} {
		tries := 0
		if err := inDayDir(dir, nil, func() error { tries++; return c.err }); err != c.err || tries != c.tries {
			t.Errorf("%v: %d tries, got %v", c.err, tries, err)
		}
	}
}
