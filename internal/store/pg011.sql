-- The tables of 011.sql. Account and report IDs are native UUIDs.
DROP TABLE captures;
DROP TABLE dashboards;
DROP TABLE confirmations;
DROP TABLE independent_tests;
DROP TABLE profile_preferences;
DROP TABLE reports;
CREATE TABLE accounts (
    id UUID PRIMARY KEY,
    login TEXT NOT NULL CHECK (login=lower(login) AND length(login) BETWEEN 3 AND 32),
    role TEXT NOT NULL CHECK (role IN ('admin','user')),
    hash TEXT NOT NULL,
    last_vehicle BIGINT NOT NULL CHECK (last_vehicle >= 0),
    created BIGINT NOT NULL
);
CREATE UNIQUE INDEX account_login ON accounts(login);
CREATE TABLE account_codes (
    account UUID PRIMARY KEY REFERENCES accounts(id),
    digest TEXT NOT NULL,
    expires BIGINT NOT NULL
);
CREATE TABLE account_sessions (
    digest TEXT PRIMARY KEY,
    account UUID NOT NULL REFERENCES accounts(id),
    expires BIGINT NOT NULL
);
CREATE INDEX session_account ON account_sessions(account);
CREATE TABLE vehicles (
    id TEXT PRIMARY KEY,
    owner UUID REFERENCES accounts(id),
    vin_digest TEXT NOT NULL,
    suffix TEXT NOT NULL CHECK (length(suffix)=4),
    number BIGINT NOT NULL CHECK (number > 0),
    name TEXT CHECK (name IS NULL OR length(name) BETWEEN 1 AND 80),
    created BIGINT NOT NULL
);
CREATE UNIQUE INDEX vehicle_owner ON vehicles(owner, id);
CREATE UNIQUE INDEX owner_vehicle ON vehicles(owner, vin_digest);
CREATE UNIQUE INDEX owner_number ON vehicles(owner, number);
CREATE TABLE reports (
    id UUID PRIMARY KEY,
    owner UUID REFERENCES accounts(id),
    vehicle TEXT NOT NULL,
    created BIGINT NOT NULL,
    result BYTEA NOT NULL,
    engine TEXT NOT NULL,
    first_export BYTEA NOT NULL,
    second_export BYTEA,
    name TEXT CHECK (name IS NULL OR length(name) BETWEEN 1 AND 80),
    inputs_expired BIGINT,
    profile TEXT NOT NULL CHECK (profile::json IS NOT NULL),
    FOREIGN KEY (owner, vehicle) REFERENCES vehicles(owner, id) DEFERRABLE INITIALLY DEFERRED
);
CREATE UNIQUE INDEX report_owner ON reports(owner, id);
CREATE INDEX owner_history ON reports(owner, created DESC);
CREATE INDEX vehicle_history ON reports(vehicle, created DESC);
CREATE TABLE confirmations (
    report UUID NOT NULL REFERENCES reports(id),
    algorithm TEXT NOT NULL,
    from_s DOUBLE PRECISION NOT NULL,
    to_s DOUBLE PRECISION NOT NULL,
    owner UUID REFERENCES accounts(id),
    created BIGINT NOT NULL,
    PRIMARY KEY (report, algorithm, from_s, to_s),
    FOREIGN KEY (owner, report) REFERENCES reports(owner, id) DEFERRABLE INITIALLY DEFERRED
);
CREATE TABLE dashboards (
    report UUID NOT NULL REFERENCES reports(id),
    algorithm TEXT NOT NULL,
    from_s DOUBLE PRECISION NOT NULL,
    to_s DOUBLE PRECISION NOT NULL,
    owner UUID REFERENCES accounts(id),
    start_pct DOUBLE PRECISION NOT NULL CHECK (start_pct BETWEEN 0 AND 100),
    end_pct DOUBLE PRECISION NOT NULL CHECK (end_pct BETWEEN 0 AND 100),
    created BIGINT NOT NULL,
    PRIMARY KEY (report, algorithm, from_s, to_s),
    FOREIGN KEY (owner, report) REFERENCES reports(owner, id) DEFERRABLE INITIALLY DEFERRED
);
CREATE TABLE captures (
    report UUID PRIMARY KEY REFERENCES reports(id),
    owner UUID REFERENCES accounts(id),
    captured TEXT NOT NULL CHECK (captured ~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}$' AND captured::date IS NOT NULL),
    created BIGINT NOT NULL,
    FOREIGN KEY (owner, report) REFERENCES reports(owner, id) DEFERRABLE INITIALLY DEFERRED
);
CREATE TABLE profile_preferences (
    vehicle TEXT PRIMARY KEY,
    owner UUID REFERENCES accounts(id),
    variant TEXT NOT NULL,
    version BIGINT NOT NULL CHECK (version > 0),
    created BIGINT NOT NULL,
    FOREIGN KEY (owner, vehicle) REFERENCES vehicles(owner, id) DEFERRABLE INITIALLY DEFERRED
);
CREATE TABLE independent_tests (
    id TEXT PRIMARY KEY,
    owner UUID REFERENCES accounts(id),
    vehicle TEXT NOT NULL,
    created BIGINT NOT NULL,
    revision BIGINT NOT NULL CHECK (revision > 0),
    data TEXT NOT NULL CHECK (data::json IS NOT NULL),
    FOREIGN KEY (owner, vehicle) REFERENCES vehicles(owner, id) DEFERRABLE INITIALLY DEFERRED
);
CREATE INDEX vehicle_tests ON independent_tests(vehicle);
UPDATE schema_version SET version=11;
