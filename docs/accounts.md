# Accounts

With accounts, each person signs in with a username and a password and sees only their own vehicles and reports. A VIN gives no access then. **Accounts are not the default.** A server without this setting works as before.

This page is for the operator. The [design](accounts-design.md) explains the reasons, and [rollout and operation](accounts-rollout.md) the details of assignment, deletion and backup.

## Access setting

`packtrace serve --access VALUE` selects who can open reports:

| Value | VIN and vehicle password | Accounts |
| --- | --- | --- |
| `vin`, the default | Open the history of the VIN, see [Vehicle passwords](passwords.md) | Off. No sign-in, and account sessions are ignored |
| `both` | The same, for reports without an account | On |
| `accounts` | Open nothing. The start page has the sign-in and the upload of a [public report](public-reports.md), and vehicle sessions are ignored | On |

- A report belongs to an account or to a VIN history, never to both. In `both`, the VIN does not show the reports of an account, also not with the vehicle password, and an account does not show the history of the VIN.
- You can change the value at each start. No change of the value deletes data. With `vin`, the reports of accounts stay hidden until accounts are on again.
- A change of the value ends no session. An ignored session works again when its access is on again, until its normal end. To end it before, sign out or set a new password.
- `both` is for the time of the change. Keep it short, because a VIN history without a vehicle password is open to everyone who knows the VIN.
- **An admin can read all reports** in `both` and `accounts`, also those of a VIN history with a vehicle password.

## First admin

On the first start with `both` or `accounts`, Packtrace creates one admin before it accepts requests.

| Variables | First admin |
| --- | --- |
| None | Username `admin`, password `admin` |
| `PACKTRACE_ADMIN_USER` and `PACKTRACE_ADMIN_PASS` | Your values. The username has 3 to 32 of the characters `a-z`, `0-9`, `.`, `_` and `-`, the password 12 to 128 characters. A line break at the end of the password does not count |
| Only one of them, or an invalid or empty value | The server does not start. The message names the variables and never their values |

**Risk of the default password.** Everyone who reaches the server can sign in with it, read all reports, manage accounts and change the password, so that you lose the access. **Before the server can be reached from a network**, set both variables for the first start, or sign in locally and change the password. The default password has no other limitation: it opens a normal session with all rights of an admin, and nothing forces you to change it. The log has a warning at each start while an admin still has it.

- The variables work only for the first start. As soon as an account exists, Packtrace ignores them, also if they are invalid. A changed variable never changes an account.
- If two servers start at the same time with the same database, exactly one admin exists afterwards.
- There is no flag for the password, because every local user can read the process list.
- The Helm chart can create the password or take it from your Secret, see its [README](../charts/packtrace/README.md#accounts).

## Change to accounts

1. Back up the database, see [Operator data lifecycle](operations.md).
2. Set both variables, or close the server to the network. Start with `--access both`, sign in, and change a default password under **Account**.
3. Add an account for each person under **Admin**, and give them their one-time code through a private channel. The code is valid for 24 hours, and the person sets the password with it.
4. [Assign](#assign-reports) the reports without an owner to the accounts, or delete them. A VIN is no proof, so confirm the owner first. `packtrace stats` shows [how many are left](operations.md#counts-and-size-by-age).
5. Start with `--access accounts`.

**Way back:** start with the value of the step before. After an assignment, a report belongs to its account and does not come back under the VIN.

## What a person can do

- **My reports** shows the reports and battery tests of all own vehicles. The VIN in a `.brc` file selects the vehicle, or adds it. For a file without a VIN, Packtrace asks for the vehicle. To compare two snapshots, open the vehicle first.
- Two people can have the same VIN, for example before and after a sale. Each one has an own vehicle and sees nothing of the other.
- A person can [delete](operations.md#deletion-in-an-account) own reports, own battery tests and an empty vehicle. This needs no admin.
- The page **Account** changes the password and the username, both with the present password. **Sign out everywhere** ends all sessions, also the one in this browser.

## What an admin can do

- **Accounts:** add and delete accounts, issue one-time codes, and change usernames and roles. The code appears only once. A person who forgot the password gets a new code in the same way.
- **All reports** and **Reports without an account:** open every report and battery test, but not change it. Only the owner can do that.
- **Present password.** Three actions give a person the access of an admin, so they need the password of the admin who does them: a new account with the role Admin, the role Admin for an existing account, and a code for another admin. So a stolen session is not sufficient. Your own username and password change only on the page **Account**.
- **Last admin.** You cannot delete the last admin who has set a password, or take the role away.
- **After you remove an admin**, by deletion or by a new role, issue new codes for all accounts whose code is still open. The removed admin can know these codes.
- **A deleted account** leaves its reports and battery tests without an owner. Only admins see them. A new account with the same username does not get them back.

### Assign reports

Open a report or a battery test under **Admin** and select the link to assign it. The page lists the entries at the same place, at most 500 reports and 500 tests. Select each entry on its own, because one VIN history can have entries of an earlier and of the present owner.

- For a VIN history, also enter the VIN. The server stores only a digest and compares it with your entry.
- The entries go to the vehicle of the account with the same VIN, or to a new one. All others stay at their place.
- The earlier owner cannot see the entries any more and must sign in again. For a VIN history, everyone who has the vehicle open must open it again.
- On the same page you can delete entries without an owner. You cannot delete entries of an account.

## Lost access

- **A person forgot the password:** an admin issues a new code on the page of the account.
- **No admin can sign in:** run `packtrace admin-code --data ./data` on the host, with the storage of the server. It lists the usernames of the admins. With `--login NAME` it prints a one-time code for this admin, who enters it on the page `/code`. The command creates no account and gives nobody the role. It can run while the server runs.
- **Somebody else used the default password:** use the recovery above. Then check all accounts and the owners of the reports.

## Sessions and log

A session ends 12 hours after the sign-in, or 30 days after it with **Remember me**. Use does not extend it. A new password, a changed role and a deleted account end all sessions of the account.

The access log has the account ID and the username for each request of an account, and no VIN. See [Storage and deployment](deployment.md).
