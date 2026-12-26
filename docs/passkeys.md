# Passkeys

A passkey on a phone, computer or security key signs a person in to an existing [account](accounts.md) without a username and a password. Passkeys are optional. The password, the one-time codes of an admin and the check of the present password stay as they are.

## Turn on passkeys

Start the server with its public address:

```sh
packtrace serve --passkey-origin https://packtrace.example.test
```

In the Helm chart, set `passkeyOrigin`. The address has HTTPS, so all cookies get the attribute `Secure`, also without `--secure-cookies` or `secureCookies`. Without the setting, the server has no routes and no forms for passkeys.

- **Exact address.** Use the address that the browser shows, with `https`, the host name in lower case and the port if it is not 443. No path and no IP address. The server refuses other values at the start.
- **The server compares every answer with this address**, and never with a header of the request. So a wrong or changed proxy cannot move a passkey to another site. Give people only this address. Under another address of the same server, passkeys fail and the password works.
- **One host name for each server.** A test server needs its own host name. A passkey of one server then never works on the other one.
- **Reverse proxy:** nothing besides TLS and the paths `/sign-in/passkey` and `/account/passkeys` is necessary. The proxy must not change the policy `connect-src 'self'` in the header `Content-Security-Policy`.

**A new host name makes all passkeys useless**, because they belong to the host name. People then sign in with the password, revoke the old passkeys and add new ones. A change of only the port keeps them. To go back to passwords only, remove the setting. The stored passkeys stay and work again with the same host name.

## Add, use and revoke

- **Add:** under **Account**, enter a name in any language and the present password. The device asks for its PIN, fingerprint or face. An account can have 20 passkeys. Change the default password of the first admin before you add one.
- **Sign in:** use **Sign in with a passkey**. The session is the same as with a password: 12 hours, or 30 days with **Remember me**, and with the present role.
- **Revoke:** open the passkey under **Account** and enter the present password. It cannot sign in any more. Sessions that it opened stay, so use **Sign out everywhere** for a lost device.

| Change of the account | Passkeys |
| --- | --- |
| New username, password or role | Stay |
| New one-time code, not used yet | Stay |
| One-time code used | All revoked, because it is the way back after somebody else used the account |
| Account deleted | All deleted. A new account with the same username does not get them |

An admin sees no passkeys of other people. For a person who lost a device and the password, issue a one-time code.

## What the server stores and checks

- For each passkey: a random ID, the ID and the public key of the credential, its counter, the name, and the dates of its creation and last use. The first passkey gives the account a random handle of 64 bytes. It says nothing about the person. The server asks for no attestation and stores neither one nor the model of the device.
- A sign-in needs the correct address, host name, challenge, operation, handle and signature, and a device that verified the person. A counter that does not increase is refused, because it can be a copy of the key. All refusals look the same.
- A challenge has 32 random bytes and works once, for 5 minutes, in the browser and for the operation that started it. Adding a passkey also needs the same session and the same password until the end.
- The server checks the account and the passkey again in the transaction that opens the session.
- The log has no name, credential, handle, challenge or answer of a passkey.

| Limit | Value | Answer above it |
| --- | --- | --- |
| Sign-ins that wait for a device | No limit. The browser keeps its signed challenge, and the server stores only used ones | – |
| Passkeys that an account adds at the same time | 1 | The earlier one must start again |
| Sign-ins with one passkey, also successful ones | 5 in one minute | The same refusal as for a wrong passkey, for the rest of the minute. The password works |
| Passkeys that sign in | 1,000 different ones in one minute | The same refusal for a further one |
| Used challenges that have not ended | At most 30 for each passkey and 30,000 for the server. This follows from the two limits above | – |

The server refuses a challenge after its end of 5 minutes. A used one can stay in memory a little longer: the server removes ended ones when somebody uses a passkey, at most once in a second.

The used challenges, the attempts and the key of the signature are in memory. A restart ends all started sign-ins, and people start again.

## Backup and restore

A backup contains the passkeys, but no private key. `packtrace copy-to-postgres` copies them.

**A restore also brings back passkeys that somebody revoked after the backup**, like old passwords. If a device was lost since then, revoke its passkey again after the restore, or issue a one-time code for the account and let the person use it. Sessions, codes and challenges do not come back.
