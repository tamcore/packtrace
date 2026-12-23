CREATE TABLE confirmations (
    report TEXT NOT NULL REFERENCES reports(id),
    algorithm TEXT NOT NULL,
    from_s REAL NOT NULL,
    to_s REAL NOT NULL,
    created INTEGER NOT NULL,
    PRIMARY KEY (report, algorithm, from_s, to_s)
);
PRAGMA user_version=10;
