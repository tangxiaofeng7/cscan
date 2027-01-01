"""Synthetic process results only. No historical source is executed."""

import io
import json
from pathlib import Path
import subprocess
import unittest
from contextlib import redirect_stderr, redirect_stdout
from unittest.mock import patch

if __package__:
    from . import replay_go_fixtures as fixtures
    from . import replay_regressions as replay
else:
    import replay_go_fixtures as fixtures
    import replay_regressions as replay


PACKAGE = "cscan/internal/example"
TEST = "TestReceipt"
CHILD = TEST + "/empty.value/sub+(1)"


def event(action, test="", **fields):
    row = {"Package": PACKAGE, "Action": action, **fields}
    if test:
        row["Test"] = test
    return row


def assertion(test=TEST, message="example_test.go:23: got 1, want 2\n"):
    return event("output", test, Output=message, OutputType="error")


GREEN = [event("start"), event("run", TEST), event("pass", TEST), event("pass")]
RED = [*GREEN[:2], assertion(), event("fail", TEST), event("fail")]


class LauncherReplayTests(unittest.TestCase):
    def test_only_the_launcher_assertion_counts_as_a_reproduction(self):
        passed, failed = b"DEV_LAUNCHER_PASSED", b"DEV_LAUNCHER_ASSERTION_FAILED"
        with patch.object(replay.subprocess, "check_output", return_value=b"# stub"), \
                patch.object(replay.subprocess, "run") as run:
            for code, stdout, expected in [
                (0, passed + b"\r\n", "pass"), (1, failed, "fail"), (0, failed, "no-result"),
                (1, passed, "no-result"), (1, b"", "no-result"), (2, failed, "no-result"),
                (1, failed + b"\nUnexpected error", "no-result"),
            ]:
                with self.subTest(code=code, stdout=stdout):
                    run.return_value = subprocess.CompletedProcess([], code, stdout=stdout)
                    self.assertEqual(replay.run_static("old", "windows", "launcher", {}), expected)


class GoReplayTests(unittest.TestCase):
    def test_replay_files_match_the_registered_packages_and_test_names(self):
        # A shallow PR checkout can check these contracts without executing
        # historical source. The format job also parses the Go fixtures.
        local = replay.inventory()["local"]
        expected = {"database.go.txt"}
        for key, (package, probe, _) in fixtures.CASES.items():
            with self.subTest(key=key):
                self.assertEqual(local[key][0], "go")
                filename = probe + ".go.txt"
                if probe in fixtures.ARCHIVED_PROBES:
                    with patch.object(fixtures, "_test_file", return_value=b"archived") as read:
                        self.assertEqual(fixtures.probe_source(probe), b"archived")
                        read.assert_called_once_with(replay.REPLAY_BASE, f"tools/testdata/replay-go/{filename}")
                    continue
                expected.add(filename)
                source = fixtures.probe_source(probe).decode("utf-8")
                self.assertRegex(source, rf"(?m)^package {Path(package).name}$")
                self.assertRegex(source, rf"(?m)^func TestReplay{probe}\(")
        self.assertEqual({file.name for file in fixtures.FIXTURES.glob("*.go.txt")}, expected)
        for key, file in {**replay.SUPPLEMENTAL_TESTS, **replay.WEB_HISTORY_CASES}.items():
            with self.subTest(key=key):
                self.assertEqual(local[key][0], "web" if file.endswith(".js") else "go")
                self.assertTrue((replay.ROOT / file).is_file(), file)

    def outcome(self, rows, code=1, title=TEST, stderr=b""):
        raw = b"".join(json.dumps(row).encode() + b"\n" for row in rows)
        output = io.StringIO()
        with patch.object(replay.subprocess, "run") as run, redirect_stdout(output), redirect_stderr(output):
            run.return_value = subprocess.CompletedProcess([], code, stdout=raw, stderr=stderr)
            result = replay.run_go(Path("stage"), "internal/example", title, {})
        self.assertEqual(output.getvalue(), "")
        args = run.call_args.args[0]
        self.assertEqual(args[-1], "./internal/example")
        if title == CHILD:
            self.assertEqual(args[args.index("-run") + 1], r"^TestReceipt$/^empty\.value$/^sub\+\(1\)$")
        return result

    def test_real_test_error_and_success_need_matching_package_and_exit(self):
        self.assertEqual(self.outcome(RED), "fail")
        self.assertEqual(self.outcome(GREEN, 0), "pass")
        for rows, code in ((RED, 0), (GREEN, 1), (RED, 2), (RED, -9), (RED, 137)):
            with self.subTest(code=code):
                self.assertEqual(self.outcome(rows, code), "no-result")
        for rows in (RED, GREEN):
            code = int(rows is RED)
            for invalid in (
                [{**r, "Package": PACKAGE + "2"} for r in rows],
                [*rows[:-1], event(rows[-1]["Action"], Package=PACKAGE + "2")],
                [*rows[:-1], event("pass" if code else "fail")],
                rows[1:], rows[:1] + rows[2:], rows[:-1], rows[:-2] + rows[-1:],
                rows + rows[-1:], rows[:-2] + rows[-2:] * 2,
                rows[:-2] + rows[-2:][::-1],
                [*rows[:2], event("run", TEST), *rows[2:]],
                [*rows[:2], event("run", TEST + "More"), event("pass", TEST + "More"), *rows[2:]],
            ):
                with self.subTest(code=code, events=invalid):
                    self.assertEqual(self.outcome(invalid, code), "no-result")

    def test_nested_names_and_parallel_children_propagate_failures(self):
        # A slash in t.Run's label need not have its own intermediate run event.
        child = [
            *GREEN[:2], event("run", CHILD), event("pause", CHILD), event("cont", CHILD),
            event("attr", CHILD, Key="kind", Value="example"),
        ]
        failed = [assertion(CHILD), event("fail", CHILD), *RED[-2:]]
        self.assertEqual(self.outcome(child + failed, title=CHILD), "fail")
        self.assertEqual(self.outcome(child + [event("pass", CHILD), *GREEN[-2:]], 0, CHILD), "pass")
        sibling = TEST + "/second"
        parallel = [*child[:4], event("run", sibling), event("pass", sibling), *child[4:], *failed]
        self.assertEqual(self.outcome(parallel), "fail")
        self.assertEqual(self.outcome(parallel, title=CHILD), "no-result")
        self.assertEqual(self.outcome(RED, title=CHILD), "no-result")
        self.assertEqual(self.outcome(child + failed[:-2] + GREEN[-2:], 0), "no-result")
        self.assertEqual(self.outcome(child + RED[2:]), "no-result")
        self.assertEqual(self.outcome(child[:4] + failed), "no-result")
        self.assertEqual(self.outcome(child + [event("skip", CHILD), *RED[2:]]), "no-result")
        self.assertEqual(self.outcome(child + [event("skip", CHILD), *GREEN[-2:]], 0), "no-result")

    def test_only_an_actual_test_diagnostic_is_failure_evidence(self):
        frame = event("output", TEST, Output="--- FAIL: TestReceipt (0.00s)\n", OutputType="frame")
        for output in ([], [frame], [event("output", TEST, Output="ordinary log\n")],
                       [assertion(message="  \n")], [assertion(TEST + "/different")],
                       [event("output", TEST, Output="continuation", OutputType="error-continue")]):
            with self.subTest(output=output):
                self.assertEqual(self.outcome(RED[:2] + output + RED[-2:]), "no-result")
        self.assertEqual(self.outcome(GREEN[:2] + [assertion()] + GREEN[-2:], 0), "no-result")
        legacy = event("output", TEST, Output="    old_test.go:18: expected a nonempty value\n")
        with patch.object(Path, "read_text", return_value="\n" * 17 + '  t.Fatalf("expected a nonempty value")'):
            self.assertEqual(self.outcome(RED[:2] + [legacy] + RED[-2:]), "fail")
        for line in ('t.Log("expected a nonempty value")', 't.Logf("t.Fatal(%v)", value)',
                     '// t.Errorf("wrong")', 't.Fail()', ''):
            with self.subTest(line=line), patch.object(Path, "read_text", return_value="\n" * 17 + line):
                self.assertEqual(self.outcome(RED[:2] + [legacy] + RED[-2:]), "no-result")
        with patch.object(Path, "read_text") as read:
            outside = event("output", TEST, Output="    ../old_test.go:18: unexpected\n")
            self.assertEqual(self.outcome(RED[:2] + [outside] + RED[-2:]), "no-result")
            read.assert_not_called()
        self.assertEqual(self.outcome(RED[:2] + [legacy, frame] + RED[-2:]), "no-result")
        self.assertEqual(self.outcome(RED[:3] + [frame] + RED[-2:]), "fail")

    def test_untyped_multiline_assertions_need_the_failed_tests_own_trace(self):
        def line(text, name=TEST):
            return event("output", name, Output=text + "\n")

        log = line("    example_test.go:8: isolated database fixture")
        self.assertEqual(self.outcome(GREEN[:2] + [log] + GREEN[2:], 0), "pass")
        trace = [line("    example_test.go:18: "), line("        \tError Trace:\tcscan/pkg/example_test.go:18"),
                 line("        \tError:      \tNot equal:"), line("        \tTest:       \t" + TEST)]
        self.assertEqual(self.outcome(RED[:2] + trace + RED[-2:]), "fail")
        helper = trace[:1] + [line("    Error Trace: cscan/pkg/helper_test.go:14"),
                              line("                 cscan/pkg/example_test.go:18")] + trace[2:]
        self.assertEqual(self.outcome(RED[:2] + helper + RED[-2:]), "fail")
        other = [line("    other_example_test.go:18: ")] + helper[1:]
        self.assertEqual(self.outcome(RED[:2] + other + RED[-2:]), "no-result")
        for broken in (trace[:1], trace[:-1], trace[1:], trace[:2] + trace[3:],
                       trace[:1] + [line("    Error Trace: other_test.go:18")] + trace[2:],
                       trace[:-1] + [line("    Test: " + CHILD)]):
            self.assertEqual(self.outcome(RED[:2] + broken + RED[-2:]), "no-result")
        # A parent's fixture log cannot provide failure evidence for its child.
        child = [event("run", CHILD), event("fail", CHILD)]
        self.assertEqual(self.outcome(RED[:2] + [log] + child + RED[-2:]), "no-result")

    def test_output_frames_and_multiline_errors_do_not_substitute_for_events(self):
        setup = [
            *GREEN[:2],
            event("output", TEST, Output="=== RUN   TestReceipt\n", OutputType="frame"),
            event("artifacts", TEST, Path="results"),
            event("output", TEST, Output="    example_test.go:12: log only\n"),
        ]
        complete = [event("output", Output="ok\t" + PACKAGE + "\t0.01s\n", OutputType="frame"), event("pass")]
        self.assertEqual(self.outcome(setup + [event("pass", TEST)] + complete, 0), "pass")
        self.assertEqual(self.outcome(setup + RED[-2:]), "no-result")
        multiline = [assertion(), event("output", TEST, Output="    missing row\n", OutputType="error-continue")]
        self.assertEqual(self.outcome(setup + multiline + RED[-2:]), "fail")
        self.assertEqual(self.outcome(setup + multiline + [event("fail", TEST)] + complete), "no-result")
        child = [event("run", CHILD), assertion(CHILD), event("fail", CHILD)]
        self.assertEqual(self.outcome(setup + [assertion()] + child + RED[-2:], title=CHILD), "no-result")
        self.assertEqual(self.outcome(setup + [event("pause", TEST)] + child +
                                      [event("cont", TEST)] + RED[-2:]), "no-result")

    def test_crashes_fixture_problems_and_late_failures_are_not_regressions(self):
        for message in (
            "panic: runtime error: invalid memory address", "fatal error: out of memory",
            "panic: test timed out after 10m", "signal: killed", "exit status 2",
            "setup failed: synthetic-fixture", "permission denied", "no space left on device",
            "context deadline exceeded", "dial tcp: connection refused", "server selection timeout",
            "executable file not found in PATH", "open fixture: no such file or directory",
        ):
            with self.subTest(message=message):
                self.assertEqual(self.outcome(RED[:2] + [assertion(message=message)] + RED[-2:]), "no-result")
        late = [event("output", Output="pan"), event("output", Output="ic: synthetic-fixture\n")]
        self.assertEqual(self.outcome(RED[:-1] + late + RED[-1:]), "no-result")
        self.assertEqual(self.outcome(RED, stderr=b"fatal error: synthetic-fixture"), "no-result")
        self.assertEqual(self.outcome(RED + [{"Action": "build-fail", "ImportPath": "dep"}]), "build-error")
        self.assertEqual(self.outcome([*RED[:-1], event("fail", FailedBuild="dep")]), "build-error")
        build = {"Action": "build-output", "ImportPath": "dep", "Output": "compiler warning\n"}
        self.assertEqual(self.outcome([build] + GREEN, 0), "pass")

    def test_skip_timeout_and_malformed_events(self):
        for rows in ([], [event("start"), event("skip")],
                     [*GREEN[:2], event("skip", TEST), event("pass")],
                     GREEN + [None], GREEN + [{}], GREEN + [event("unexpected")]):
            self.assertEqual(self.outcome(rows, 0), "no-result")
        with patch.object(replay.subprocess, "run") as run:
            run.return_value = subprocess.CompletedProcess([], 1, stdout=b'{"incomplete"', stderr=b"")
            self.assertEqual(replay.run_go(Path("stage"), "internal/example", TEST, {}), "no-result")
            run.side_effect = subprocess.TimeoutExpired("go", 300)
            self.assertEqual(replay.run_go(Path("stage"), "internal/example", TEST, {}), "no-result")
