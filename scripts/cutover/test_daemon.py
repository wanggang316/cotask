"""Exercise prompt accounting with a scripted claim stream and no live database."""

import unittest
from unittest.mock import Mock, patch

with patch.dict("sys.modules", {"online": Mock()}):
    import daemon


def reason(item):
    return f"A schedule woke you: Run the schedule {item}."


class ConsumptionTest(unittest.TestCase):
    def setUp(self):
        self.delivered = []
        self.ledger = {}
        self.jobs = []
        lab = Mock()
        lab.request.side_effect = self.request
        lab.query.side_effect = self.query
        stub = patch.object(daemon, "lab", lab)
        stub.start()
        self.addCleanup(stub.stop)

    def request(self, port, path, body=None, *args, **kwargs):
        if path.endswith("/claim"):
            return {"task": self.jobs.pop(0) if self.jobs else None}
        if path == "/deliver":
            self.delivered.append(body["body"])
            return {"status": "accepted"}

    def query(self, query, args=()):
        if "select status" in query:
            return [("completed",)]
        if "select seq" in query:
            return [(i,) for i, reply in enumerate(self.delivered) if reply == args[1]]
        return []

    def batch(self, expected, actual, point="day2"):
        why = "".join(f"- {reason(item)}\n" for item in actual)
        self.jobs.append(
            {
                "id": str(len(self.delivered)),
                "env": {"COTASK_ROLE": "bot", "COTASK_TURN_TOKEN": "fixture"},
                "prompt": f"## Why you are woken\n\n{why}\n## History\n{reason('s1')}",
            }
        )
        daemon.consume(
            0,
            point,
            {key: ("bot", reason(key)) for key in expected},
            ledger=self.ledger,
        )

    def test_retry_carries_already_consumed_item(self):
        self.batch(["s1"], ["s1"])
        with self.assertRaisesRegex(AssertionError, "duplicate.*s1"):
            self.batch(["s2"], ["s2", "s1"])
        self.assertEqual(self.delivered, ["ack day2 s1"])

    def test_missing_item(self):
        with self.assertRaises(AssertionError):
            self.batch(["s1", "s2"], ["s2"])

    def test_duplicate_within_one_turn(self):
        with self.assertRaisesRegex(AssertionError, "duplicate.*s1"):
            self.batch(["s1"], ["s1", "s1"])

    def test_distinct_items_can_share_one_turn_and_recur(self):
        for point in ("day1", "day2"):
            self.batch(["s1", "s2"], ["s2", "s1"], point)
        self.assertEqual(self.delivered, ["ack day1 s1,s2", "ack day2 s1,s2"])


if __name__ == "__main__":
    unittest.main(verbosity=2)
