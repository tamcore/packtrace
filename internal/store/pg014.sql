-- The same as 014.sql.
ALTER TABLE accounts ADD COLUMN handle TEXT;
CREATE UNIQUE INDEX account_handle ON accounts(handle);
CREATE TABLE account_passkeys (
    id TEXT PRIMARY KEY,
    account UUID NOT NULL REFERENCES accounts(id),
    credential_id TEXT NOT NULL,
    credential TEXT NOT NULL CHECK (credential::json IS NOT NULL),
    name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
    created BIGINT NOT NULL,
    used BIGINT
);
CREATE UNIQUE INDEX passkey_credential ON account_passkeys(credential_id);
CREATE INDEX passkey_account ON account_passkeys(account);
UPDATE schema_version SET version=14;
