# Pull requests are linked to tasks and kept current by a webhook

Status: Accepted

A task shows its pull requests: number, title, state, checks, and if it can be merged. A click opens the pull request.

A pull request belongs to a task when its head branch is the branch of the task's workspace (`cotask/<identifier>`), or when its title, branch or body names the identifier of the task (for example `Closes ENG-12`).

GitHub sends `pull_request`, `check_suite`, `check_run` and `status` events to a webhook of the server. The server checks the signature with a shared secret, stores the new state, and reconciles the task. A merged pull request moves its task to the first state of the category `done`, unless the task is already there. Failed checks and a pull request that is closed without a merge wake the owner.

A webhook needs a public address. A local server has none, so the webhook is tested on the production deployment. A handler agent also reports the URL of its pull request in its delivery, so a local server shows the link without the live state.

We rejected polling with `gh` from the daemon as the main path: it is late, it spends API calls, and it depends on a machine that is online.
