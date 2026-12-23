-- The schema of 001.sql to 010.sql. Column names and their order equal SQLite, because the statements are shared.
CREATE TABLE reports (
    id TEXT PRIMARY KEY,
    vehicle TEXT NOT NULL,
    created BIGINT NOT NULL,
    result BYTEA NOT NULL,
    engine TEXT NOT NULL,
    first_export BYTEA NOT NULL,
    second_export BYTEA,
    name TEXT CHECK (name IS NULL OR length(name) BETWEEN 1 AND 80),
    inputs_expired BIGINT,
    profile TEXT NOT NULL DEFAULT '{"Provenance":"legacy"}' CHECK (profile::json IS NOT NULL)
);
CREATE INDEX vehicle_history ON reports(vehicle, created DESC);
CREATE TABLE sessions (
    digest TEXT PRIMARY KEY,
    vehicle TEXT NOT NULL,
    suffix TEXT NOT NULL,
    expires BIGINT NOT NULL,
    vin TEXT NOT NULL DEFAULT ''
);
CREATE INDEX session_vehicle ON sessions(vehicle);
CREATE TABLE credentials (
    vehicle TEXT PRIMARY KEY,
    hash TEXT NOT NULL
);
CREATE TABLE setup_codes (
    vehicle TEXT PRIMARY KEY,
    digest TEXT NOT NULL,
    expires BIGINT NOT NULL
);
CREATE TABLE confirmations (
    report TEXT NOT NULL REFERENCES reports(id),
    algorithm TEXT NOT NULL,
    from_s DOUBLE PRECISION NOT NULL,
    to_s DOUBLE PRECISION NOT NULL,
    created BIGINT NOT NULL,
    PRIMARY KEY (report, algorithm, from_s, to_s)
);
CREATE TABLE dashboards (
    report TEXT NOT NULL REFERENCES reports(id),
    algorithm TEXT NOT NULL,
    from_s DOUBLE PRECISION NOT NULL,
    to_s DOUBLE PRECISION NOT NULL,
    start_pct DOUBLE PRECISION NOT NULL CHECK (start_pct BETWEEN 0 AND 100),
    end_pct DOUBLE PRECISION NOT NULL CHECK (end_pct BETWEEN 0 AND 100),
    created BIGINT NOT NULL,
    PRIMARY KEY (report, algorithm, from_s, to_s)
);
CREATE TABLE profile_preferences (
    vehicle TEXT PRIMARY KEY,
    variant TEXT NOT NULL,
    version BIGINT NOT NULL CHECK (version > 0),
    created BIGINT NOT NULL
);
CREATE TABLE independent_tests (
    id TEXT PRIMARY KEY,
    vehicle TEXT NOT NULL,
    created BIGINT NOT NULL,
    revision BIGINT NOT NULL CHECK (revision > 0),
    data TEXT NOT NULL CHECK (data::json IS NOT NULL)
);
CREATE INDEX vehicle_tests ON independent_tests(vehicle);
CREATE TABLE captures (
    report TEXT PRIMARY KEY REFERENCES reports(id),
    captured TEXT NOT NULL CHECK (captured ~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}$' AND captured::date IS NOT NULL),
    created BIGINT NOT NULL
);
CREATE TABLE schema_version (version BIGINT NOT NULL);
INSERT INTO schema_version VALUES (10);
