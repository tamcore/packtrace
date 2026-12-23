CREATE TABLE reports (
    id TEXT PRIMARY KEY,
    vehicle TEXT NOT NULL,
    created INTEGER NOT NULL,
    result BLOB NOT NULL,
    engine TEXT NOT NULL,
    first_export BLOB NOT NULL,
    second_export BLOB
);
CREATE INDEX vehicle_history ON reports(vehicle, created DESC);
CREATE TABLE sessions (
    digest TEXT PRIMARY KEY,
    vehicle TEXT NOT NULL,
    suffix TEXT NOT NULL,
    expires INTEGER NOT NULL
);
PRAGMA user_version=1;
