CREATE TABLE captures (
    report TEXT PRIMARY KEY REFERENCES reports(id),
    captured TEXT NOT NULL CHECK (captured IS date(captured)),
    created INTEGER NOT NULL
);
PRAGMA user_version=10;
