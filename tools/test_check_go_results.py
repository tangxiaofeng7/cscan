import io
import json
import re
import subprocess
import sys
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path

if __package__:
    from . import check_go_results
else:
    import check_go_results


PORT = ("cscan/api/internal/svc", "TestNewServiceContext_InvalidRedis_ReturnsError")
URI = ("cscan/internal/model", "TestScanDiff_DeleteOlderThan")


def events(case, status="pass"):
    package, name = case
    return [
        dict(Package=package, Action="start"),
        dict(Package=package, Test=name, Action="run"),
        dict(Package=package, Test=name, Action=status),
        dict(Package=package, Action="pass"),
    ]


def discovery(package, *names, terminal="pass"):
    return [
        dict(Package=package, Action="start"),
        *(dict(Package=package, Action="output", Output=name + "\n") for name in names),
        dict(Package=package, Action=terminal),
    ]


class TestDiscovery(unittest.TestCase):
    def verify(self, rows, packages, passed, *, invalid=False):
        stream = (json.dumps(row).encode() + b"\n" for row in rows)
        output = io.StringIO()
        with redirect_stdout(output), redirect_stderr(output):
            if invalid:
                with self.assertRaises(ValueError) as error:
                    check_go_results.verify_discovery(stream, packages, passed)
                self.assertNotIn("sensitive-fixture", str(error.exception))
                self.assertNotIn("TestPrivate", str(error.exception))
            else:
                check_go_results.verify_discovery(stream, packages, passed)
        self.assertNotIn("sensitive-fixture", output.getvalue())
        self.assertNotIn("TestPrivate", output.getvalue())
        return output.getvalue()

    def test_interleaved_packages_empty_package_and_go_identifiers(self):
        package, empty = "cscan/internal/example", "cscan/internal/empty"
        names = ["Test", "Test_foo", "Test123", "Test中文", "TestPrivate"]
        rows = discovery(package, *names, "sensitive-fixture", "Testhelper", "ok\tpackage\t0.1s")
        rows[1:1] = discovery(empty, "?   \tpackage\t[no test files]", terminal="skip")
        rows.insert(0, dict(Action="build-output", ImportPath="dep", Output="sensitive-fixture"))
        passed = {(package, name) for name in names + ["TestPrivate/sub", "FuzzExample", "Example"]}
        output = self.verify(rows, {package, empty}, passed)
        self.assertIn("5", output)
        self.assertIn("2", output)

    def test_missing_or_extra_top_level_test_and_wrong_package(self):
        first, second = "cscan/internal/example", "cscan/internal/other"
        rows = discovery(first, "TestPrivate") + discovery(second, "Test")
        both = {(first, "TestPrivate"), (second, "Test")}
        self.verify(rows, {first, second}, both)
        for passed in (
            {(second, "Test")}, {(first, "TestPrivate")}, both | {(first, "TestExtra")},
            {(second, "Test"), (second, "TestPrivate")}, {(second, "Test"), (first, "TestPrivate/sub")},
        ):
            self.verify(rows, {first, second}, passed, invalid=True)

    def test_skip_pattern_only_matches_whole_test_names(self):
        command = [sys.executable, check_go_results.__file__, "--skip-pattern"]
        pattern = re.compile(subprocess.check_output(command, text=True).strip())
        for _, name in check_go_results.OPTIONAL_TESTS:
            with self.subTest(name=name):
                self.assertIsNotNone(pattern.search(name))
                for other in ("TestOther", "Test" + name, name + "More", name[:-1]):
                    self.assertIsNone(pattern.search(other))
        self.assertNotEqual(subprocess.run(command + ["log.jsonl"], capture_output=True).returncode, 0)

    def test_only_the_exact_optional_integration_is_exempt(self):
        other = "cscan/internal/example"
        self.assertEqual(check_go_results.OPTIONAL_TESTS, {
            ("cscan/api/internal/logic", "TestMCPNativeJobsARTEXTLS"),
            ("cscan/api/internal/mcpbridge", "TestMCPInsightsARTEXCoreToolTLS"),
            ("cscan/api/internal/mcpbridge", "TestDockerARTEX"),
            ("cscan/internal/scanner", "TestToolsFollowEgress"),
            ("cscan/worker/internal/worker", "TestEgressKeepsTaskLifecycle"),
        })
        for package, name in check_go_results.OPTIONAL_TESTS:
            with self.subTest(name=name):
                rows = discovery(package, name, name + "More") + discovery(other, name)
                passed = {(package, name + "More"), (other, name)}
                self.assertIn("2", self.verify(rows, {package, other}, passed))
                for omitted in passed:
                    self.verify(rows, {package, other}, passed - {omitted}, invalid=True)

    def test_reject_incomplete_skipped_or_malformed_discovery_without_raw_output(self):
        package = "cscan/internal/example"
        rows = discovery(package, "TestPrivate")
        for invalid in (
            [], rows[1:], rows[:-1], rows + rows, rows + rows[1:], rows[:1] + rows,
            rows[:2] + rows[1:], rows + discovery("sensitive-fixture"),
            discovery(package, "TestPrivate", terminal="skip"), discovery(package, "TestPrivate", terminal="fail"),
            rows + [dict(Action="build-fail", ImportPath="sensitive-fixture")],
            [rows[0], dict(rows[1], Test="TestPrivate"), *rows[1:]],
            [rows[0], dict(rows[1], Action="run"), *rows[1:]],
            [rows[0], dict(rows[1], Output=None), *rows[1:]],
            rows + [None], rows + [{}], rows + [dict(Action="start", Package=[])],
        ):
            with self.subTest(rows=len(invalid)):
                self.verify(invalid, {package}, {(package, "TestPrivate")}, invalid=True)
        self.verify(rows, {package, "cscan/missing"}, {(package, "TestPrivate")}, invalid=True)
        with self.assertRaises(ValueError) as error:
            check_go_results.verify_discovery([b'{"sensitive-fixture":'], {package}, set())
        self.assertNotIn("sensitive-fixture", str(error.exception))


class CheckGoResults(unittest.TestCase):
    def check_log(self, rows, expected, suffix=""):
        data = "".join(json.dumps(row) + "\n" for row in rows) + suffix
        captured = io.StringIO()
        with redirect_stdout(captured), redirect_stderr(captured):
            code = check_go_results.check(io.BytesIO(data.encode("utf-8")))
        self.assertEqual(code, expected)
        self.assertNotIn("sensitive-fixture", captured.getvalue())
        result = subprocess.run(
            [sys.executable, "-X", "utf8", str(Path(__file__).with_name("check_go_results.py"))],
            input=data, capture_output=True, encoding="utf-8", timeout=10,
        )
        output = result.stdout + result.stderr
        self.assertEqual(result.returncode, expected, output)
        self.assertNotIn("sensitive-fixture", output)
        return output

    def test_skipped_mongo_tests_despite_package_success(self):
        result = self.check_log(events(PORT, "skip") + events(URI, "skip"), 1)
        for _, name in (PORT, URI):
            self.assertIn(name, result)
        self.assertIn("跳过 2", result)

    def test_parallel_packages_and_package_without_tests(self):
        rows = [row for pair in zip(events(PORT), events(URI)) for row in pair]
        rows += [dict(Package="empty", Action="start"), dict(Package="empty", Action="skip")]
        self.assertIn("通过 2", self.check_log(rows, 0))

    def test_missing_or_wrong_package_is_not_proof(self):
        result = self.check_log(events(PORT) + events(("wrong", URI[1])), 1)
        self.assertIn(URI[0], result)
        self.check_log([], 1)

    def test_package_removed_from_invocation_is_detected(self):
        data = "".join(json.dumps(event) + "\n" for event in events(URI) + events(PORT))
        expected = {URI[0], PORT[0]}
        with redirect_stdout(io.StringIO()):
            self.assertEqual(check_go_results.check(io.StringIO(data), expected_packages=expected), 0)
            with_extra = data + "".join(json.dumps(row) + "\n" for row in events(("extra", "Example")))
            self.assertEqual(check_go_results.check(io.StringIO(with_extra), expected_packages=expected), 1)
            expected.add("cscan/internal/logprivacy")
            self.assertEqual(check_go_results.check(io.StringIO(data), expected_packages=expected), 1)

    def test_unrelated_skip_and_child_failure_are_visible(self):
        for outcome in ("fail", "skip"):
            with self.subTest(outcome=outcome):
                rows = events(URI) + events(PORT)
                rows[-2:-2] = [
                    dict(Package=PORT[0], Test=PORT[1] + "/child/sensitive-fixture", Action=action)
                    for action in ("run", outcome)
                ]
                self.assertIn("子测试", self.check_log(rows, 1))
        self.check_log(events(PORT) + events(URI) + events(("pkg", "TestOther"), "skip"), 1)

    def test_subtest_must_finish_inside_its_top_level_test(self):
        good = events(URI) + events(PORT)
        child = {"Package": PORT[0], "Test": PORT[1] + "/case/sensitive-fixture"}
        start, done = (dict(child, Action=action) for action in ("run", "pass"))
        # A slash in a single t.Run label need not start an intermediate test.
        for offset in (-3, -1):
            self.check_log(good[:offset] + [start, done] + good[offset:], 1)
        self.check_log(good[:-2] + [start, good[-2], done, good[-1]], 1)
        between = [dict(child, Action=action) for action in ("run", "pause", "cont", "attr", "artifacts", "pass")]
        self.check_log(good[:-2] + between + good[-2:], 0)
        for actions in (("run", "pause", "pass"), ("run", "cont", "pass"), ("pause",), ("attr",)):
            bad = [dict(child, Action=action) for action in actions]
            self.check_log(good[:-2] + bad + good[-2:], 1)

    def test_build_failure_truncation_and_invalid_input(self):
        good = events(URI) + events(PORT)
        self.check_log(good + [dict(Action="build-fail", ImportPath="pkg")], 1)
        self.check_log(good[:-1], 1)
        self.check_log(good[:-2] + good[-1:], 1)
        self.check_log(good + [dict(Package="pkg", Action="fail")], 1)
        self.check_log(good, 2, '{"sensitive-fixture":')
        self.check_log(good, 2, '[]')

    def test_no_raw_output_in_diagnostics(self):
        self.assertEqual(check_go_results.test_location("cscan/api", "TestSave/sensitive-fixture"), " cscan/api TestSave")
        self.assertEqual(check_go_results.test_location("cscan/api [cscan/api.test]", ""), " cscan/api")
        self.assertEqual(check_go_results.test_location("outside", "TestSave"), "")
        rows = events(PORT) + events(URI)
        rows.insert(1, dict(Package=PORT[0], Action="output", Output="sensitive-fixture"))
        self.check_log(rows, 0)
        self.check_log(rows + events(("sensitive-fixture", "TestData"), "skip"), 1)
        self.check_log(rows + [dict(Action="build-fail", ImportPath="sensitive-fixture")], 1)
        self.check_log(rows + events(("extra", "TestData/sensitive-fixture"))[:-2], 1)

    def test_repeated_or_out_of_order_package_is_not_complete(self):
        good = events(PORT) + events(URI)
        self.check_log(good + events(PORT), 2)
        self.check_log(good[:-2] + good[-2:][::-1], 1)
        self.check_log(good[:-1] + [dict(Package=URI[0], Action="skip")], 1)

    def test_invalid_or_duplicate_start(self):
        self.check_log([{}], 2)
        self.check_log([dict(Package="x", Action="unknown")], 2)
        self.check_log([events(PORT)[1]], 2)
        self.check_log(events(PORT)[:2] + events(PORT)[1:], 2)


if __name__ == "__main__":
    unittest.main()
