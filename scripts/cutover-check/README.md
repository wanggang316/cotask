# COT-65 acceptance supplement

Keep merge and deployment on hold. Run from a macOS clone with Go 1.24.3, BSD sed, Bash and Python 3.11 or later. Fetch PR heads 128, 130 and 131 if the objects below are missing. The run uses only temporary exports and loopback servers. Keep generated databases and credentials private.

```bash
set -o pipefail
bash scripts/cutover-check/run.sh | tee /tmp/c65-check.log
```

The runner imports the synthetic seed, HTTP client and build steps from e01d4b26aad3134b1673b03b9bf611fee788d7a0. It exports main 2200a2663f0b6b55d9a8feb7fa05bb7f0b203d27, stock #128 d303691dcb4c8b0f0c5bc2f4cb4fb63d79c3452f and selected relay files from #130 9c0d2240784cdc03cb1896237ac1959a696c0809. The relay bridge, scratch queue and recovery build are lab assumptions. The printed working directory contains servers.log. Use v3 attachment 01M9WWZ03XEYWMD0PJCC152FH3 for the unchanged scheduler and recovery experiments. COT-56 attachment 01M9WYPFDK3YG6GZBGMJ7BZRS9 covers invalid data.

## Cross-project replay

Two 0030 channel messages receive 100 Continue before migration. Both have the same sender, text, client ID, sequence 5 and part 1. The second project's history is synthetic padding. After candidate readiness the base server accepts each last byte. The candidate receives identical bytes and handles two partial route requests across a second port switch. The first case targets ENG-1 and OPS-1. The second moves ENG-2 by HTTP after its first forward so both receipts refer to one room. A separate original with the correct project stamp must survive for each project. The test checks the original, binding, source and route action after each replay and after migration recheck and restart. The bot grants stay active.

## Owner grant

The control with no original stamp holds a legacy request across queue installation. In two separate cases a compatible producer records a grant and publishes one quoted reply. The unmodified candidate then either stops before the first periodic sweep or stays up until the sweep produces a notice. The recovery build receives the exact request with its original token. Compare owner.projectId, the running job and both generations on either side of stock operation. A 409 after loss of the project stamp does not show revocation. See COT-54 attachment 01M9WZ588FMQJNHQR5F4N3XNPG for the combination matrix.

## Write progress

The live trial starts three closed-loop clients against the old port before a failed startup and staged migration. The prepared trial runs the same migration before load, with the original process still alive. Both use 80,001 bindings. The foreground client patches a project. A separate Go process commits runtime heartbeats. The read client uses the task endpoint. A client mutex serializes these two writers and implements the candidate's required admission gate. Only the live trial closes it for migration steps under load. Other open sockets and server loops are outside this gate.

Activation spans candidate process launch through the first authenticated ready read. Ready holds a separate old-port request at 100 Continue. Routing starts at the atomic client port change and includes the first 100 ms of traffic on the new port. Drain holds the connection for another 100 ms, finishes the old message, checks its receipt and then stops the old process. After drain the new port must return the same receipt on replay. This tests coordinated drain before shutdown. It does not claim arbitrary requests survive SIGTERM.

Recount the ordered timeline from the repository root with the following command.

```bash
python3 -B scripts/cutover-check/verify.py /tmp/c65-check.log
```

Times are Unix microseconds. Accepted marks a load attempt. Admitted marks acquisition of the mutex. Each writer's SQLite trigger records a sequence and statement time in the transaction. Visible follows the writer's return and an independent read of that exact sequence. These bound the commit time. Complete marks client completion. The checker requires at least one admission through visibility entirely within each non-swap phase for each writer. It also checks the database counts in the live driver. No latency target is assumed.

The phase report separates visible writes from completions. Peak and end pending count attempts without visible commits, including the executing writer. The deliberately held connection has its own held_end column and held/flushed timestamps. Maximum latency counts attempts in the phase where they complete. A zero latency with zero completions means no sample. Block records a request for the gate, drained begins exclusive use and release ends it. The combined visibility gap includes the time between observations on both sides of the gate. It can exceed the gate interval. No claim of uninterrupted service follows from eventual success.

### Recorded run on d303691

Both runs rejected the bad startup and recorded zero load failures. Values are foreground/background completions, followed by pending writes at phase end. The load peaked at two pending writers in each phase. The separate old connection stayed open through routing and completed once during drain.

| Phase | Live completions | Live pending | Prepared completions | Prepared pending |
| --- | ---: | ---: | ---: | ---: |
| Activation | 42/45 | 0 | 40/42 | 0 |
| Routing | 20/22 | 0 | 18/21 | 1 |
| Drain | 19/22 | 0 | 23/24 | 0 |

The check held the gate for 145.873 ms. The longest of 161 copy holds took 8.398 ms. The swap held it from 1797343078290168 to 1797343078651776 us. During those 361.608 ms, 74 reads and zero writes completed. Two writers waited. The longest combined visibility gap reached 363.183 ms with migration and 6.653 ms in the prepared run. This isolates a required pause in the staged protocol. No test establishes continuous progress for all writers.

The immediate replay retained the project stamp and returned 200. After the periodic sweep emitted notice 6 the stamp was missing and replay returned 409. The job stayed running with unchanged generations. Both cases retained a single scoped room receipt and a single quoted post. The initially unstamped case returned 409 on recovery with no scoped receipt or channel post.
