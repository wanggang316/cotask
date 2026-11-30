# A machine connects with a credential of its own, from a connect command

Status: Accepted

A daemon runs on a machine of the person and works for the server. Before this decision, the only way to get a credential was `cotask login`: the person typed a password in the terminal, and the daemon then sent the JWT of that login. The JWT expires after 30 days, the person cannot revoke it for one machine, and the server cannot tell machines apart.

## The connect command

The Agents page of the web app gives one command for one machine:

```
cotask connect https://cotask.example.com --token ctc_…
```

The person copies it and runs it on the machine. No password goes to the terminal, and the Settings page has no list of tokens to manage.

The token in the command is a **connect code**. The server makes it when a person who is logged in asks for the command. It works one time and for 15 minutes, because a command stays in the history of a shell.

`cotask connect` sends the code with the id and the name of the machine. The server gives back a **machine token**. The CLI saves it with the address of the server in its configuration (mode 0600) and starts the daemon again. The CLI and the daemon of that machine send the machine token from then on.

## The machine token

- It does not expire. A daemon must not stop after 30 days.
- It belongs to one machine (the id of its daemon). A new connection of the same machine revokes the token before it.
- The person revokes it with "Disconnect" in the list of runtimes. The runtimes of the machine go offline, and the daemon gets 401.
- It is a login of the person for all of the API, the same as a JWT. The CLI on that machine uses it for `cotask task`, `cotask room`, and the other commands. This server has one user, so a smaller scope has no use now.

  > **Changed (COT-7).** The server now has many users. The token is still a login of its user for all of the API, and it reaches all the teams of that user; it gives no access to the data of other users. A token with a smaller scope is still out of scope. The first Google link to a user with a password revokes the machine tokens of that user (see Identity in the glossary).
- The database keeps only the SHA-256 of a connect code and of a machine token. Each is 24 random bytes, so a slow hash is not necessary.

`cotask login` with a password continues to work, for a person who wants the CLI without a daemon.

## Rejected

- A page of access tokens in Settings. The person must make a token, name it, copy it, and then build the command. The connect command does these steps in one.
- A long-lived token directly in the command. The command stays in the history of the shell, and with it a credential that does not expire.
- A longer life for the JWT. It is not revocable for one machine and does not identify the machine.
- Authorization in the browser (a device flow): `cotask connect` opens the browser and the person approves. It is a good second step, and it can give out the same machine token. It is not necessary for a daemon on the machine where the person has the web app open.
