CREATE TABLE dashboards (
    report TEXT NOT NULL REFERENCES reports(id),
    algorithm TEXT NOT NULL,
    from_s REAL NOT NULL,
    to_s REAL NOT NULL,
    start_pct REAL NOT NULL CHECK (start_pct BETWEEN 0 AND 100),
    end_pct REAL NOT NULL CHECK (end_pct BETWEEN 0 AND 100),
    created INTEGER NOT NULL,
    PRIMARY KEY (report, algorithm, from_s, to_s)
);
PRAGMA user_version=7;
