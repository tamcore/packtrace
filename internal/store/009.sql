CREATE TABLE independent_tests (
    id TEXT PRIMARY KEY,
    vehicle TEXT NOT NULL,
    created INTEGER NOT NULL,
    revision INTEGER NOT NULL CHECK (revision > 0),
    data TEXT NOT NULL CHECK (json_valid(data))
);
CREATE INDEX vehicle_tests ON independent_tests(vehicle);
PRAGMA user_version=9;
