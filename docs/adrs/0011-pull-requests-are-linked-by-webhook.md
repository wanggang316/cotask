# Pull requests are linked to tasks and kept current by a GitHub App

Status: Accepted (revised 2026-11-22: a GitHub App replaces a webhook on each repository)

A task shows its pull requests: number, title, state, checks, and if it can be merged. A click opens the pull request.

A pull request belongs to a task when its head branch is the branch of the task's workspace (`cotask/<identifier>`), or when its title, branch or body names the identifier of the task (for example `Closes ENG-12`).

## A GitHub App is the connection

The operator of an installation registers one GitHub App for it. A person installs the App on an account and selects the repositories, one time. GitHub then sends the events of all those repositories to the one webhook of the App. A new repository needs no configuration when the App has access to all repositories of the account.

GitHub sends `pull_request`, `check_run` and `status` events, and `installation` and `installation_repositories` events, to the webhook. The server checks the signature with the secret of the App, stores the new state, and reconciles the task. A merged pull request moves its task to the first state of the category `done`, unless the task is already there. Failed checks and a pull request that is closed without a merge wake the owner.

The server keeps the installations and their repositories from the events. It also learns the repositories of an installation from each other event, because each event of an App names its installation. An installation belongs to a team only after the setup URL verifies it with GitHub (see ADR 0013); an event without an installation changes nothing. Thus the list is correct also when the server did not get the event of the installation. The Settings page shows the accounts and the repositories that are connected, and has the link that installs the App.

A webhook needs a public address. A local server has none, so the App is tested on the production deployment. A handler agent also reports the URL of its pull request in its delivery, so a local server shows the link without the live state.

## Steps

1. The webhook of the App and the list of installations. The server needs only the name of the App and the secret of its webhook. This step is implemented.
2. The server reads GitHub with the private key of the App: it gets the state of a pull request that a person or a delivery links, and it gets again what a lost event did not bring.
3. The App writes as `<app>[bot]`: a comment of the owner on a pull request, a check with the verdict of a review, a merge.

Steps 2 and 3 need the id and the private key of the App. They are not implemented.

## Rejected

- A webhook on each repository. Each repository needs configuration and a person forgets it, and the server has no identity on GitHub. Its events name no installation, so they do not find a team: the server ignores them since COT-16.
- A webhook that the server creates through the API when a person adds a repository. The server must then keep a token of a person with the permission to administer repositories.
- Polling with `gh` from the daemon as the main path: it is late, it spends API calls, and it depends on a machine that is online.
