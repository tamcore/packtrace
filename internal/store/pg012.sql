CREATE TABLE summaries (
    report UUID PRIMARY KEY REFERENCES reports(id) ON DELETE CASCADE,
    engine TEXT NOT NULL,
    profile TEXT NOT NULL CHECK (profile::json IS NOT NULL),
    data BYTEA NOT NULL,
    intervals BYTEA NOT NULL
);
DROP INDEX vehicle_history;
CREATE INDEX vehicle_history ON reports(vehicle, created DESC, id, owner, name, inputs_expired);
UPDATE schema_version SET version=12;
