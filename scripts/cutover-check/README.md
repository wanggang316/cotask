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
