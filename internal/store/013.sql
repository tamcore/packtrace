-- Only accounts have access now, so nothing reads the passwords, codes and sessions of the access by VIN.
DROP TABLE setup_codes;
DROP TABLE credentials;
DROP TABLE sessions;
PRAGMA user_version=13;
