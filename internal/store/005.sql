ALTER TABLE reports ADD COLUMN name TEXT CHECK (name IS NULL OR length(name) BETWEEN 1 AND 80);
PRAGMA user_version=5;
