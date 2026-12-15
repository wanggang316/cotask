# COT-65 first activation lab

**Keep rollout on hold.** The goal is to test whether the first live transition from 0030 preserves service, write progress, scheduler authority and delivery on one SQLite file. A passing run reproduces the failures below as well as the protected cases.

## Reproduce

Use macOS, Bash, BSD sed, Python 3.11 or later, Go 1.24.3 and a clone with the following Git objects. Fetch the PR heads if the objects are absent. The script reads exact revisions and only edits private archives.

| Input | Revision |
| --- | --- |
| main and scheduler | 2200a2663f0b6b55d9a8feb7fa05bb7f0b203d27 |
| COT-56 staged 0031, PR #128 | de5223bf628186022ebf44f17b8da7ace446a42a |
| Relay sources and 0032/0033 from PR #130 | 9c0d2240784cdc03cb1896237ac1959a696c0809 |

From the repository root, run the following commands.

```bash
set -o pipefail
bash scripts/cutover/run.sh | tee /tmp/cot65-run.log
grep -E 'PASS |summary |longest-combined|gate-us swap|relay-during-copy' /tmp/cot65-run.log
```

The previous 2913be4 control is in COT-65 attachment 01M9WRX0C3NMTZ97WNZ5RDRJXZ. The v2 control used 5b517ce0531aeb6f2586e3c4461ec541a5d11785 (attachment 01M9WV5AW5MEYJSNVV8K5NDV1F). Only the staged candidate changed among the three pinned inputs.

The first line names a new private directory. It contains servers.log, executable files and disposable databases. Keep fixture and databases private. They contain synthetic access tokens. The harness needs no installed service, production settings or backup. It reuses the COT-62 v2 handoff fixture, COT-63 generation checks and COT-64 split delivery and queue experiments. See COT-56 log 01M9WR41C3J1HAEDMD3SBTR8TZ for the earlier 100 Continue control. No migration ownership changes.

## AC1. Admission and progress

The three de5223b runs use 80,001 bindings each. A bad secrets key forces a candidate startup failure. The original process continues to serve authenticated requests. A test client selects the new loopback port only after a successful task read. The original and bridge processes stay up until the split request finishes. The candidate binary runs migrate-0031 with one step per drained interval.

| Target and publication time | Reads | Project writes | Background writes | Reads during swap | Swap ms | Longest combined gap ms |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Candidate, drain | 624 | 406 | 435 | 74 | 400.996 | 403.037 |
| Compatible, drain | 572 | 378 | 400 | 73 | 360.366 | 362.384 |
| Compatible, copy | 571 | 377 | 398 | 74 | 369.746 | 374.267 |

All three streams completed work in each of six intervals. The counts in each summary cover startup, failed readiness to migration, migration, activation, drain and post-drain. Zero load failures. Maximum read, foreground and background latencies were 4.738, 398.735 and 399.680 ms. Both writers were pending in each longest gap. **Writes stopped during swap.** No latency threshold was assumed.

The timeline uses Unix microseconds. Each accepted entry is a load generator attempt. Admitted means the client acquired the writer gate. A SQLite trigger records the statement time and sequence in the same transaction. Visible records the first check from a separate connection after the API or worker returned. These two timestamps bound the commit. Complete ends the client measurement. The exact storage flush time is unknown. The independent Go worker calls HeartbeatRuntimes and RelayOwners. The combined gap covers project writes and heartbeats. Relay publication has its own timestamp. In the copy case it committed between batches at cursor 500 of 80,001.

Block, drained and release delimit each step. Gate-us reports its start, end, duration and pending load at release. Longest-combined-gap-us gives duration, endpoints, peak pending and pending immediately before the next observation. The two closed-loop writers bound the load. The gate controls test callers only. It cannot intercept arbitrary open sockets, sweeps or scheduler writes. The HTTP instances start their normal loops with no due items during overlap.

## AC2. Authority and atomicity

A separate process test loads two real run_only triggers and two wakeups before transfer. It calls the Go due queries and tick handlers directly. Without protection each wakeup produces two events after a late batch. Exit 65 after advancement loses one schedule event and one wakeup. The oracle checks each ID, planned time, run completion, fire count and destination independently.

The protected test transfers the epoch and installs SQLite guards in one transaction. Legacy batches resume both before and after the successor processes the work. All eight attempts hit the guards. A zero-row wakeup update can still lead to an insert, so the guard covers events too. A cooperating old process rejects all four items on epoch mismatch.

The successor uses a dedicated single connection, BEGIN IMMEDIATE, an epoch and due-time check, and a transaction-local gate. Store transactions use savepoints. Two process exits after advancement roll back the incomplete items. Two more starts leave one event per item. These guards only apply to the tested database operations. They do not undo committed advancements or cover task creation or external callbacks. A manual run_only event passes only if its run ID matches a pending manual run in that project. The passive server runs the HTTP handlers with the automatic scheduler disabled. A manual POST must complete and emit one matching event. The driver and guards are lab code.

### Interrupted legacy advancement

The lab refuses to transfer authority if the latest advancement of a fixture item lacks a unique matching event. The check and epoch update share a write transaction. In the loss case two legacy processes exit after advancing s1 and w1 respectively. The epoch stays at one. A separate unsafe copy bypasses the check and starts the successor twice to prove that both missing occurrences stay missing. The lab cannot reconstruct past authorization or repair arbitrary historical omissions.

### From due time to daemon receipt

The run recorded seven distinct completed jobs and seven durable acknowledgements across four schedule occurrences and three wakeup occurrences. The protected run uses a one-shot wakeup, a daily wakeup and two daily schedules. On day two a separate connection holds the writer lock before s2. The scheduler exits with SQLITE_BUSY (5) after committing s1. The lab verifies the s1 event and consumes its job before retrying. The conflict occurs at BEGIN. COT-54 separately exercised a snapshot conflict (517).

For each day the lab joins schedule events by run ID and matches wakeups by plannedAt. It checks the next due time, occurrence count and destination. A synthetic daemon claims each job, checks its prompt reasons, starts it, delivers an acknowledgement and completes it through the HTTP API. Each occurrence must appear once in the consumed inputs. The lab checks durable replies separately. Multiple reasons may share a turn. These checks exercise the server protocol with scripted replies. They do not run an external model.

Run `python3 -B scripts/cutover/test_daemon.py` from the repository root for the prompt controls. They simulate the daemon transport. The scheduled input check reads every reason in the prompt and records the job ID by due time and item ID across retries. An s2 retry that also contains the consumed s1 must fail before delivery. A single job with s1 and s2 once each must pass, including when both recur on another day. The controls also check omission and repetition within one job.

## AC3. Delivery

### Source project and replay

The base server sends 100 Continue before staged migration. A channel message finishes after the candidate is ready. The candidate accepts a route for that message across a second port switch. The lab checks the original room event, client ID, project, source sequence, part and ENG-1 binding at completion, exact replay and replay after a second migration check and restart. The same bot grant remains active. In the v2 control the route returned 200 with no sourceProject on the original. With de5223b the same marked original survives all three checks. This case uses stock binaries. It does not repeat the COT-56 damaged data matrix.

### Owner delivery and notices

- An old owner request receives 100 Continue before installation. Its last byte arrives after the switch. First completion, byte-identical replay and replay after a candidate restart all return 200. Room counts grow from one to two to three. No scoped receipt, queue entry or channel post exists. The compatible instance rejects the old grant with 409.
- With a scoped grant, the bridge finishes a partial request after queue replacement. A separate case carries a pending row through replacement. Each retains the original task, project, source 1, part 1, job and both generations. Active replays return 200. Two compatible starts leave one room receipt and one quoted post. Replay after completion returns 409.
- After relay publication a new channel input on stock #128 also generates a notice for the same help text. The compatible target produces zero such notices. Count notices separately from posts.

Each target also receives the same channel input in a clean control without a help request. That input starts one bot job. These runs send the new input before the first independent notice sweep. Only this ordering showed zero additional jobs. In the sweep-first control, stock #128 also started an extra job (COT-54 attachment 01M9WVFJTVW9DV8C45GTAKWYR4 on 5b517ce). After the input, the candidate includes the notice in the reason for the same job. The compatible builds omit it. The lab checks the job ID, prompt, matching turn_started event and the job set after both restarts.

The lab installs scratch equivalents of 0032/0033 under stable SQL names before 0031. Promotion rebuilds the queue, copies pending rows and retains counters and revocation triggers. It writes markers only in the disposable file. This assumes compatible producers, a coordinated promotion and a known grant from the start. It cannot recover missing authorization history. The bridge and recovery builds combine selected relay files with the old and new APIs. Recovery sweeps every 100 ms. No stock PR supplies this whole path.

## AC4. Forward recovery

After a new channel receipt, the lab kills the target, promotes the scratch queue and seeds one due wakeup. Two sequential compatible starts on the same inode each run one scheduler. The original receipt sequence survives replay, the wakeup advances once with one event, and integrity and foreign keys pass. This tests forward recovery with a service gap. Target backup restoration, production admission, uninterrupted writes and safe handoff of an already running unmodified fleet remain open.

A separate thread reads the task on the same port before the kill and until it recovers. Each probe-gap-us line records the last success, first and last failures, first recovered success, failure count and spacing between successes. The thread waits 5 ms between attempts. These samples bound the interruption. The ordinary load stops before the crash. The second restart checks persistence only.

| Target and publication time | Failed probes | First to last failure ms | Last to next success ms |
| --- | ---: | ---: | ---: |
| Candidate, drain | 26 | 185.159 | 201.349 |
| Compatible, drain | 27 | 192.276 | 208.001 |
| Compatible, copy | 27 | 189.255 | 203.925 |

The synthetic daemon completes the old owner job after the recovery wakeup arrives, then processes the input and the wakeup. The second start checks both acknowledgements, the original help and all bot IDs. The daemon performs the completion explicitly. Automatic completion of an abandoned job remains outside this test.
