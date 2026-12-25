-- The same as 013.sql.
DROP TABLE setup_codes;
DROP TABLE credentials;
DROP TABLE sessions;
UPDATE schema_version SET version=13;
