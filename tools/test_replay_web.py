import tempfile
from pathlib import Path
import unittest
from unittest.mock import patch

if __package__:
    from . import replay_regressions as replay
else:
    import replay_regressions as replay


class ReplayAuditTests(unittest.TestCase):
    def test_replay_preserves_historical_selectors_and_does_not_change_daily_checks(self):
        current = {"abcdef0": ("web", "current.test.js", "retired feature"),
                   "1234567": ("go", "pkg", "TestAddedLater")}
        archive = b"abcdef0\tdescription\tweb\toriginal.test.js\told behavior\n"
        with patch.object(replay, "original", side_effect=[b"", archive]):
            historical = replay.replay_cases(current)
        self.assertEqual(historical["abcdef0"], ("web", "original.test.js", "old behavior"))
        self.assertEqual(historical["1234567"], current["1234567"])
        self.assertEqual(current["abcdef0"][1], "current.test.js")
        with patch.object(replay, "original", return_value=archive):
            with self.assertRaisesRegex(ValueError, "abcdef0"):
                replay.replay_cases({})

    def test_no_partial_history_or_broken_positive_control(self):
        expected = set(range(50))
        results = {i: ("fail", "pass") for i in expected}
        results[0] = ("build-error", "pass")
        self.assertTrue(replay.audit_passes(results, expected))
        self.assertFalse(replay.audit_passes(results, expected | {50}))
        # 48/49 rounds to 98% but is below the required threshold.
        self.assertFalse(replay.audit_passes({k: results[k] for k in range(49)}, range(49)))
        self.assertFalse(replay.audit_passes({}, set()))
        for outcome in (("error", "pass"), ("fail", "fail"), ("fail", "no-result")):
            self.assertFalse(replay.audit_passes({**results, 0: outcome}, expected))
        for outcome in (("pass", "pass"), ("no-result", "pass"), ("build-error", "pass")):
            self.assertFalse(replay.audit_passes({**results, 1: outcome}, expected))


class BrowserReplayTests(unittest.TestCase):
    def report(self, name, message=None):
        run = {"status": "failed" if message else "passed", "retry": 0,
               "errors": [{"message": message}] if message else []}
        test = {"status": "unexpected" if message else "expected", "projectId": "chromium",
                "expectedStatus": "passed", "results": [run]}
        spec = {"title": name, "file": "fixture.spec.js", "tests": [test]}
        return {
            "errors": [], "suites": [{"specs": [spec]}],
            "stats": {"flaky": 0, "skipped": 0, "expected": int(not message), "unexpected": int(bool(message))},
        }

    def outcome(self, data, code, selection=None):
        return replay.browser_outcome(data, "web/e2e/fixture.spec.js", "receipt", code, 1, selection=selection)

    def test_two_revisions_must_run_the_same_named_cases(self):
        selection = set()
        red = self.report("receipt A", "Error: expect(locator).toContainText(\x1b[31mexpected\x1b[0m)")
        self.assertEqual(self.outcome(red, 1, selection), "fail")
        self.assertEqual(self.outcome(self.report("receipt B"), 0, selection), "no-result")
        self.assertEqual(self.outcome(self.report("receipt A"), 0, selection), "pass")
        self.assertEqual(self.outcome(red, 0), "no-result")
        red["stats"]["unexpected"] = 0
        self.assertEqual(self.outcome(red, 1), "no-result")

    def test_setup_failure_retry_or_wrong_project_cannot_prove_detection(self):
        bad = self.report("receipt A", "Error: launch failed\n  await expect(locator).toHaveText('x')")
        self.assertEqual(self.outcome(bad, 1), "no-result")
        for change in ("project", "retry", "extra", "status"):
            red = self.report("receipt A", "Error: expect(locator).toHaveText('x')")
            test = red["suites"][0]["specs"][0]["tests"][0]
            if change == "project":
                test["projectId"] = "other"
            elif change == "retry":
                test["results"][0]["retry"] = 1
            elif change == "extra":
                test["results"][0]["errors"].append({"message": "cleanup failed"})
            else:
                test["status"] = "expected"
            with self.subTest(change=change):
                self.assertEqual(self.outcome(red, 1), "no-result")


class WebReplayTests(unittest.TestCase):
    target = Path("tests/local.test.js")

    def outcome(self, rows, code, *, selection=None, **changes):
        data = {
            "numFailedTests": sum(row["status"] == "failed" for row in rows),
            "numPassedTests": sum(row["status"] == "passed" for row in rows),
            "success": code == 0,
            "testResults": [{"name": str(self.target), "assertionResults": rows}],
            **changes,
        }
        return replay.web_outcome(data, self.target, "confirmed", code, selection=selection)

    def test_only_matching_executed_assertions_are_evidence(self):
        good = {"fullName": "confirmed A", "status": "passed", "failureMessages": []}
        bad = {"fullName": "confirmed B", "status": "failed", "failureMessages": ["AssertionError: expected 1"]}
        unrelated = {"fullName": "different", "status": "pending"}
        self.assertEqual(self.outcome([good, unrelated], 0), "pass")
        self.assertEqual(self.outcome([good, bad, unrelated], 1), "fail")
        retry = {**good, "failureMessages": ["AssertionError: first attempt"]}
        self.assertEqual(self.outcome([retry], 0), "no-result")
        self.assertEqual(self.outcome([retry, bad], 1), "no-result")
        self.assertEqual(self.outcome([{**bad, "failureMessages": ["Error: Unable to get .alert"]}], 1), "fail")
        for rows, code in (([unrelated], 0), ([good], 1), ([bad], 0), ([bad], 2),
                           ([good, {**bad, "status": "pending"}], 0),
                           ([good, {**bad, "fullName": "different"}], 1)):
            self.assertEqual(self.outcome(rows, code), "no-result")
        self.assertEqual(self.outcome([good], 0, success=False), "no-result")
        self.assertEqual(self.outcome([bad], 1, numFailedTests=2), "no-result")
        other = {"name": "another.test.js", "assertionResults": [bad]}
        self.assertEqual(self.outcome([bad], 1, testResults=[other]), "no-result")

    def test_broken_fixture_cannot_count_as_a_reproduced_regression(self):
        for messages in ([], ["Error: Test timed out"], ["TypeError: unavailable"],
                         ["Error: expected any number of assertion, but got none"],
                         ["Error: expected number of assertions to be 2, but got 1"],
                         ["Error: Failed to resolve import"], ["AssertionError: expected 1", "Error: setup"]):
            failed = {"fullName": "confirmed", "status": "failed", "failureMessages": messages}
            self.assertEqual(self.outcome([failed], 1), "no-result")

    def test_fix_must_pass_the_same_distinct_cases_as_the_parent(self):
        failure = {"fullName": "confirmed A", "status": "failed", "failureMessages": ["AssertionError: expected 1"]}
        a = {"fullName": "confirmed A", "status": "passed", "failureMessages": []}
        b = {"fullName": "confirmed B", "status": "passed", "failureMessages": []}
        selection = set()
        self.assertEqual(self.outcome([failure, b], 1, selection=selection), "fail")
        for rows in ([b], [b, b], [b, {**a, "fullName": "confirmed C"}], [a, a, b]):
            with self.subTest(rows=rows):
                self.assertEqual(self.outcome(rows, 0, selection=selection), "no-result")
        self.assertEqual(self.outcome([b, a], 0, selection=selection), "pass")
        self.assertEqual(self.outcome([failure, failure], 1), "no-result")

    def test_name_filter_is_literal_and_launches_a_single_file(self):
        with tempfile.TemporaryDirectory() as folder, patch.object(replay.subprocess, "run") as run:
            status = replay.run_web(Path(folder), "web/src/tests/Single.test.js", "A+ (B)", {})
            self.assertEqual(status, "no-report")
            args = run.call_args.args[0]
            self.assertIn("src/tests/Single.test.js", args)
            self.assertEqual(args[args.index("-t") + 1], r"A\+\ \(B\)")
