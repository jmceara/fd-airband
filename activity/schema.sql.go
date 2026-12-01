package activity

// SchemaVersion is stored in PRAGMA user_version.
const SchemaVersion = 1

// schema creates the activity log (fd-airband).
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
PRAGMA user_version = 1;
`
