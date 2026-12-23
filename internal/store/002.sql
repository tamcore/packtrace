CREATE TABLE credentials (
    vehicle TEXT PRIMARY KEY,
    hash TEXT NOT NULL
);
CREATE TABLE setup_codes (
    vehicle TEXT PRIMARY KEY,
    digest TEXT NOT NULL,
    expires INTEGER NOT NULL
);
CREATE INDEX session_vehicle ON sessions(vehicle);
PRAGMA user_version=2;
