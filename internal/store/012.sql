-- summaries hold what the histories show of a report, so that they do not read its result and its sources.
-- data has no intervals. The owner is only in the report, and a deleted report takes its summary along. The upgrade
-- fills the table for the reports that exist.
CREATE TABLE summaries (
    report TEXT PRIMARY KEY NOT NULL REFERENCES reports(id) ON DELETE CASCADE,
    engine TEXT NOT NULL,
    profile TEXT NOT NULL CHECK (json_valid(profile)),
    data BLOB NOT NULL,
    intervals BLOB NOT NULL
);
DROP INDEX vehicle_history;
CREATE INDEX vehicle_history ON reports(vehicle, created DESC, id, owner, name, inputs_expired);
PRAGMA user_version=12;
