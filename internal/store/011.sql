-- The six dropped tables are empty, see refuseOldData. An owner is NULL in a VIN history and after the account is deleted.
DROP TABLE captures;
DROP TABLE dashboards;
DROP TABLE confirmations;
DROP TABLE independent_tests;
DROP TABLE profile_preferences;
DROP TABLE reports;
CREATE TABLE accounts (
    id TEXT PRIMARY KEY NOT NULL,
    login TEXT NOT NULL CHECK (login=lower(login) AND length(login) BETWEEN 3 AND 32),
    role TEXT NOT NULL CHECK (role IN ('admin','user')),
    hash TEXT NOT NULL,
    last_vehicle INTEGER NOT NULL CHECK (last_vehicle >= 0),
    created INTEGER NOT NULL
);
CREATE UNIQUE INDEX account_login ON accounts(login);
CREATE TABLE account_codes (
    account TEXT PRIMARY KEY NOT NULL REFERENCES accounts(id),
    digest TEXT NOT NULL,
    expires INTEGER NOT NULL
);
CREATE TABLE account_sessions (
    digest TEXT PRIMARY KEY NOT NULL,
    account TEXT NOT NULL REFERENCES accounts(id),
    expires INTEGER NOT NULL
);
CREATE INDEX session_account ON account_sessions(account);
CREATE TABLE vehicles (
    id TEXT PRIMARY KEY NOT NULL,
    owner TEXT REFERENCES accounts(id),
    vin_digest TEXT NOT NULL,
    suffix TEXT NOT NULL CHECK (length(suffix)=4),
    number INTEGER NOT NULL CHECK (number > 0),
    name TEXT CHECK (name IS NULL OR length(name) BETWEEN 1 AND 80),
    created INTEGER NOT NULL
);
CREATE UNIQUE INDEX vehicle_owner ON vehicles(owner, id);
CREATE UNIQUE INDEX owner_vehicle ON vehicles(owner, vin_digest);
CREATE UNIQUE INDEX owner_number ON vehicles(owner, number);
-- reports.vehicle is vehicles.id, or the VIN digest in a VIN history.
CREATE TABLE reports (
    id TEXT PRIMARY KEY NOT NULL,
    owner TEXT REFERENCES accounts(id),
    vehicle TEXT NOT NULL,
    created INTEGER NOT NULL,
    result BLOB NOT NULL,
    engine TEXT NOT NULL,
    first_export BLOB NOT NULL,
    second_export BLOB,
    name TEXT CHECK (name IS NULL OR length(name) BETWEEN 1 AND 80),
    inputs_expired INTEGER,
    profile TEXT NOT NULL CHECK (json_valid(profile)),
    FOREIGN KEY (owner, vehicle) REFERENCES vehicles(owner, id) DEFERRABLE INITIALLY DEFERRED
);
CREATE UNIQUE INDEX report_owner ON reports(owner, id);
CREATE INDEX owner_history ON reports(owner, created DESC);
CREATE INDEX vehicle_history ON reports(vehicle, created DESC);
CREATE TABLE confirmations (
    report TEXT NOT NULL REFERENCES reports(id),
    algorithm TEXT NOT NULL,
    from_s REAL NOT NULL,
    to_s REAL NOT NULL,
    owner TEXT REFERENCES accounts(id),
    created INTEGER NOT NULL,
    PRIMARY KEY (report, algorithm, from_s, to_s),
    FOREIGN KEY (owner, report) REFERENCES reports(owner, id) DEFERRABLE INITIALLY DEFERRED
);
CREATE TABLE dashboards (
    report TEXT NOT NULL REFERENCES reports(id),
    algorithm TEXT NOT NULL,
    from_s REAL NOT NULL,
    to_s REAL NOT NULL,
    owner TEXT REFERENCES accounts(id),
    start_pct REAL NOT NULL CHECK (start_pct BETWEEN 0 AND 100),
    end_pct REAL NOT NULL CHECK (end_pct BETWEEN 0 AND 100),
    created INTEGER NOT NULL,
    PRIMARY KEY (report, algorithm, from_s, to_s),
    FOREIGN KEY (owner, report) REFERENCES reports(owner, id) DEFERRABLE INITIALLY DEFERRED
);
CREATE TABLE captures (
    report TEXT PRIMARY KEY NOT NULL REFERENCES reports(id),
    owner TEXT REFERENCES accounts(id),
    captured TEXT NOT NULL CHECK (captured IS date(captured)),
    created INTEGER NOT NULL,
    FOREIGN KEY (owner, report) REFERENCES reports(owner, id) DEFERRABLE INITIALLY DEFERRED
);
CREATE TABLE profile_preferences (
    vehicle TEXT PRIMARY KEY NOT NULL,
    owner TEXT REFERENCES accounts(id),
    variant TEXT NOT NULL,
    version INTEGER NOT NULL CHECK (version > 0),
    created INTEGER NOT NULL,
    FOREIGN KEY (owner, vehicle) REFERENCES vehicles(owner, id) DEFERRABLE INITIALLY DEFERRED
);
CREATE TABLE independent_tests (
    id TEXT PRIMARY KEY NOT NULL,
    owner TEXT REFERENCES accounts(id),
    vehicle TEXT NOT NULL,
    created INTEGER NOT NULL,
    revision INTEGER NOT NULL CHECK (revision > 0),
    data TEXT NOT NULL CHECK (json_valid(data)),
    FOREIGN KEY (owner, vehicle) REFERENCES vehicles(owner, id) DEFERRABLE INITIALLY DEFERRED
);
CREATE INDEX vehicle_tests ON independent_tests(vehicle);
PRAGMA user_version=11;
