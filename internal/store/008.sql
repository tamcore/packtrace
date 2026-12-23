ALTER TABLE reports ADD COLUMN profile TEXT NOT NULL DEFAULT '{"Provenance":"legacy"}' CHECK (json_valid(profile));
CREATE TABLE profile_preferences (
    vehicle TEXT PRIMARY KEY,
    variant TEXT NOT NULL,
    version INTEGER NOT NULL CHECK (version > 0),
    created INTEGER NOT NULL
);
PRAGMA user_version=8;
