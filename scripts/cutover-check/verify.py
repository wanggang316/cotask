"""Recompute per-phase progress and stalls from the ordered event stream."""

import sys
from collections import Counter
from pathlib import Path


def check(rows):
    _, _, name, original = rows[0]
    print(
        name,
        "phase us read front_visible back_visible front_done back_done peak_pending end_pending held_end latency_us_read/front/back",
    )
    starts = {}
    admitted = {}
    visible = {}
    done = {}
    phases = {}
    phase = ""
    block = drained = None
    pending = set()
    held = False
    route = original
    left = None
    gaps = []
    peak = 0
    gates = []
    counts = Counter()
    latencies = Counter()
    expected = (
        ["baseline", "fallback"]
        + (["copy", "swap", "resume"] if name == "live" else [])
        + ["activation", "ready", "routing", "drain", "after"]
    )
    for raw, event, *fields in rows:
        t = int(raw)
        if event in ("phase", "end"):
            if phases:
                values = [
                    counts[k]
                    for k in ("read", "front", "back", "front_done", "back_done")
                ]
                print(
                    name,
                    phase,
                    t - phases[phase],
                    *values,
                    peak,
                    len(pending),
                    int(held),
                    *(latencies[k] for k in ("read", "front", "back")),
                )
                assert values[0] > 0
                if phase == "swap":
                    assert values[1:] == [0] * 4 and len(pending) == 2
                else:
                    assert all(values), (phase, values)
                    for kind in ("front", "back"):
                        assert counts[kind + "_inside"] > 0, (phase, kind)
            if event == "end":
                break
            phase = fields[0]
            phases[phase] = t
            if phase == "routing":
                route = fields[1]
                assert route != original and held
            counts.clear()
            latencies.clear()
            peak = len(pending)
        elif event == "held":
            assert phase == "ready" and fields == [original]
            held = True
        elif event == "flushed":
            assert held and phase == "drain" and fields[0] == original
            held = False
        elif event == "block":
            block = t
        elif event == "drained":
            drained = t
            assert block <= drained
        elif event == "release":
            gates.append((fields[0], block, drained, t, len(pending)))
        elif event in ("accepted", "admitted", "visible", "complete"):
            kind, i = fields[:2]
            key = kind, int(i)
            if event == "accepted":
                assert key not in starts
                starts[key] = t
                if kind != "read":
                    pending.add(key)
                    peak = max(peak, len(pending))
            elif event == "admitted":
                assert key in pending and key not in admitted
                assert kind == "back" or fields[2] == route
                admitted[key] = t
            elif event == "visible":
                assert key in pending and admitted[key] <= t
                assert int(fields[2]) == len(visible) + 1 and fields[3] == kind
                pending.remove(key)
                visible[key] = t
                counts[kind] += 1
                if admitted[key] >= phases[phase]:
                    counts[kind + "_inside"] += 1
                if left is not None:
                    gaps.append((t - left, left, t))
                left = t
            else:
                assert key not in done and (
                    kind == "read" or (key in visible and visible[key] <= t)
                )
                done[key] = t
                counts["read" if kind == "read" else kind + "_done"] += 1
                latencies[kind] = max(latencies[kind], t - starts[key])
    assert rows[-1][1] == "end" and list(phases) == expected
    assert not pending and not held and starts.keys() == done.keys()
    assert sum(r[1] == "readiness-failed" for r in rows) == 1
    assert sum(r[1] == "flushed" for r in rows) == 1
    assert admitted.keys() == visible.keys()
    for kind in ("read", "front", "back"):
        [n] = [int(r[3]) for r in rows if r[1:3] == ["total", kind]]
        assert sum(k == kind for k, i in done) == n
    for stage in ("check", "copy"):
        pauses = [(b - a, a, b, n) for k, _, a, b, n in gates if k == stage]
        if pauses:
            print(stage, len(pauses), "longest hold us/start/end/pending", *max(pauses))
    for kind, block, drained, release, n in gates:
        assert not any(drained < t < release for t in visible.values())
        if kind == "swap":
            print(
                "swap block/drained/release/duration/pending",
                block,
                drained,
                release,
                release - drained,
                n,
            )
    assert sum(g[0] == "swap" for g in gates) == int(name == "live")
    if name == "prepared":
        assert not gates
    print(
        name,
        "longest combined visible gap us",
        *max(gaps),
        "failures",
        len(starts) - len(done),
    )


def main():
    rows = [line.split() for line in Path(sys.argv[1]).read_text().splitlines()]
    trials = [i for i, row in enumerate(rows) if row[1:2] == ["trial"]]
    assert [rows[i][2] for i in trials] == ["live", "prepared"]
    for i in trials:
        end = next(j for j in range(i, len(rows)) if rows[j][1] == "end")
        check(rows[i : end + 1])


if __name__ == "__main__":
    main()
