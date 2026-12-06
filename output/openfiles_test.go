package output

import (
	"os"
	"testing"
	"time"

	"github.com/jmceara/fd-airband/config"
)

// expired makes every recording on disk older than the age limit. (The age
// limit, not the size one: a file being written may still be empty on disk.)
func expired() Retention {
	return Retention{MaxAge: time.Hour, Now: time.Now().Add(24 * time.Hour)}
}

// sweepAll runs the harshest retention over dir, as another output sharing it
// would, and fails if it removed (or tried to remove) anything.
func sweepAll(t *testing.T, dir string) {
	t.Helper()
	res, err := Sweep(dir, expired())
	if err != nil || res.Removed != 0 {
		t.Errorf("sweep of a file being written: %+v err %v", res, err)
	}
}

// A sweep by another output sharing the directory must leave a recording in
// progress alone.
func TestSweep_OtherOutputsOpenFile_Regression2026(t *testing.T) {
	r, sink := newRec(t, config.FileOut{PerTransmission: true}, RecorderOptions{Guard: &guardFlag{}})
	if err := r.Write(frame("twr", t0, 160, true, true, false)); err != nil {
		t.Fatal(err)
	}
	sweepAll(t, r.Dir())
	if err := r.Write(frame("twr", t0, 160, false, false, true)); err != nil {
		t.Fatal(err)
	}
	recs := sink.list()
	if len(recs) != 1 || readSamples(t, recs[0].Path) != 320 {
		t.Fatalf("recordings %+v", recs)
	}
	// Once finished, the file is fair game again.
	if res, err := Sweep(r.Dir(), expired()); err != nil || res.Removed != 1 {
		t.Errorf("finished file kept: %+v err %v", res, err)
	}
}

// The file is protected from the moment it exists, not only once the recorder
// has finished setting it up.
func TestSweep_JustCreatedFile_Regression2026(t *testing.T) {
	r, sink := newRec(t, config.FileOut{PerTransmission: true}, RecorderOptions{Guard: &guardFlag{}})
	r.afterCreate = func() { sweepAll(t, r.Dir()) }
	if err := r.Write(frame("twr", t0, 160, true, true, true)); err != nil {
		t.Fatal(err)
	}
	recs := sink.list()
	if len(recs) != 1 {
		t.Fatalf("recordings %+v", recs)
	}
	if _, err := os.Stat(recs[0].Path); err != nil {
		t.Fatal(err)
	}
}
