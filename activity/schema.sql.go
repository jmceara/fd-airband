package activity

// SchemaVersion is stored in PRAGMA user_version.
const SchemaVersion = 4

// schema creates the activity log (fd-airband). Version 4 adds counters and
// counter_marks: the Activity counters kept forever (see counters.go), which
// the retention (Prune) never touches. Version 3 adds
// activity_text: the transcript of a transmission's recording (one row per
// transmission, replaced when transcribed again). Version 2 adds
// activity_aircraft: the aircraft near the channel's area when a transmission
// opened (rank 0 = first in the list: lowest, then nearest), an indication of
// who may have spoken. Every statement is idempotent, so a version 1 database
// is upgraded by running it again.
// One row per transmission that reached min_tx; start_ms is the capture time
// of the block where the squelch opened (Unix ms, UTC), duration_ms excludes
// the hang time, file is the recording of that transmission (empty = none, or
// deleted by retention).
const schema = `
CREATE TABLE IF NOT EXISTS activity (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	start_ms    INTEGER NOT NULL,
	duration_ms INTEGER NOT NULL,
	channel     TEXT    NOT NULL,
	device      TEXT    NOT NULL DEFAULT '',
	level_db    REAL    NOT NULL DEFAULT 0,
	snr_db      REAL    NOT NULL DEFAULT 0,
	cut         INTEGER NOT NULL DEFAULT 0,
	file        TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS activity_start ON activity(start_ms);
CREATE INDEX IF NOT EXISTS activity_channel_start ON activity(channel, start_ms);
CREATE INDEX IF NOT EXISTS activity_file ON activity(file) WHERE file <> '';
CREATE TABLE IF NOT EXISTS activity_aircraft (
	activity_id INTEGER NOT NULL,
	rank        INTEGER NOT NULL,
	hex         TEXT    NOT NULL DEFAULT '',
	callsign    TEXT    NOT NULL DEFAULT '',
	alt_ft      INTEGER,
	dist_km     REAL    NOT NULL DEFAULT 0,
	PRIMARY KEY (activity_id, rank)
);
CREATE INDEX IF NOT EXISTS activity_aircraft_hex ON activity_aircraft(hex);
CREATE INDEX IF NOT EXISTS activity_aircraft_callsign ON activity_aircraft(callsign);
CREATE TABLE IF NOT EXISTS activity_text (
	activity_id INTEGER PRIMARY KEY,
	text        TEXT    NOT NULL DEFAULT '',
	confidence  REAL    NOT NULL DEFAULT 0,
	language    TEXT    NOT NULL DEFAULT '',
	proc_ms     INTEGER NOT NULL DEFAULT 0,
	engine      TEXT    NOT NULL DEFAULT '',
	model       TEXT    NOT NULL DEFAULT '',
	at_ms       INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS counters (
	res    INTEGER NOT NULL,
	bucket INTEGER NOT NULL,
	family TEXT    NOT NULL,
	ckey   TEXT    NOT NULL,
	n      INTEGER NOT NULL DEFAULT 0,
	mx     INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (res, bucket, family, ckey)
);
CREATE TABLE IF NOT EXISTS counter_marks (
	name TEXT    PRIMARY KEY,
	ts   INTEGER NOT NULL
);
PRAGMA user_version = 4;
`
