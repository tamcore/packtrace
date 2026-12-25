-- The handle names an account to its passkeys. It is random, and the account gets it with its first passkey.
ALTER TABLE accounts ADD COLUMN handle TEXT;
CREATE UNIQUE INDEX account_handle ON accounts(handle);
CREATE TABLE account_passkeys (
    id TEXT PRIMARY KEY NOT NULL,       -- randomID(), for the addresses. The ID of the credential is never in one
    account TEXT NOT NULL REFERENCES accounts(id),
    credential_id TEXT NOT NULL,        -- base64url
    credential TEXT NOT NULL CHECK (json_valid(credential)), -- the public key and what its check needs
    name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
    created INTEGER NOT NULL,
    used INTEGER                        -- the last sign-in
);
CREATE UNIQUE INDEX passkey_credential ON account_passkeys(credential_id);
CREATE INDEX passkey_account ON account_passkeys(account);
PRAGMA user_version=14;
