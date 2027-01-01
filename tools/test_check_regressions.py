import io
import json
import tempfile
import unittest
from contextlib import redirect_stderr, redirect_stdout
from copy import deepcopy
from pathlib import Path
from unittest.mock import patch

if __package__:
    from . import check_compose, check_regressions as checks
else:
    import check_compose
    import check_regressions as checks


class RegressionChecks(unittest.TestCase):
    def test_original_inventory_is_retained(self):
        groups = checks.inventory()
        checks.check_floors(groups)
        for group, minimum in (("local", 131), ("review", 32), ("restoration", 28), ("configuration", 10),
                               ("functions", 11), ("assessment", 31), ("acceptance", 281),
                               ("upstream", 134), ("issues", 10), ("related", 126)):
            with self.subTest(group=group):
                cases = groups[group]
                self.assertGreaterEqual(sum(row[0] != "-" for row in cases.values()), minimum)

    def test_restoration_cases_keep_each_viewport_and_count_one_initial_render(self):
        data = json.loads(checks.REVIEW_BASELINE.read_text(encoding="utf-8"))["restoration"]
        ids = checks.restoration_ids(data)
        self.assertIn("RS-version", ids)
        self.assertIn("RS-layout-SubfinderConfig-list-360", ids)
        self.assertIn("RS-layout-SubfinderConfig-list-768", ids)
        data["version"].append("fetch")
        self.assertEqual(ids, checks.restoration_ids(data))
        data["nested"].append(data["nested"][0])
        with self.assertRaisesRegex(ValueError, "重复"):
            checks.restoration_ids(data)

    def test_configuration_history_requires_each_original_screen_and_writer(self):
        data = json.loads(checks.REVIEW_BASELINE.read_text(encoding="utf-8"))["configuration"]
        ids = checks.configuration_ids(data)
        self.assertIn("CF-Profile-360", ids)
        self.assertIn("CF-branding_config-late_response_after_edit", ids)
        for line in ("=== RUN   missing", data["observed"][0]):
            with self.subTest(line=line), self.assertRaises(ValueError):
                checks.configuration_ids({**data, "observed": data["observed"] + [line]})

    def test_missing_review_rows_and_weakened_cases_cannot_be_offset_by_counts(self):
        for group in ("functions", "assessment", "restoration", "configuration"):
            groups = checks.inventory()
            name, = checks.GROUPS[group]
            first = (checks.CATALOG / f"{name}.tsv").read_text(encoding="utf-8").splitlines()[0]
            key = first.split("\t")[0]
            for action in ("remove", "disable"):
                with self.subTest(group=group, action=action), self.assertRaisesRegex(ValueError, key):
                    if action == "remove":
                        del groups[group][key]
                    else:
                        groups[group][key] = ("-", "-", "-")
                    checks.compare_catalog(groups, {name: first})

    def test_acceptance_floor_counts_unmapped_cases_even_when_all_bound_tests_pass(self):
        groups = checks.inventory()
        groups["acceptance"] = {str(i): ("go", "example", f"Test{i}") if i < 279 else ("-", "-", "-")
                                for i in range(309)}
        with patch.object(checks.acceptance_gate, "baseline", return_value={"one": ("FAIL", {"0"})}):
            checks.check_floors(groups)
            groups["acceptance"]["278"] = ("-", "-", "-")
            with self.assertRaisesRegex(ValueError, "acceptance"):
                checks.check_floors(groups)

    def test_many_failures_from_one_uncovered_cause_cannot_be_offset_by_rare_bugs(self):
        groups = checks.inventory()
        entries = {str(i): ("go", "example", f"Test{i}") for i in range(9)}
        covered, gap = "0", "9"
        entries[gap] = ("-", "-", "-")
        groups["acceptance"] = entries
        history = {i: ("FAIL", {covered}) for i in range(9)}
        history.update(shared=("FAIL", {gap, covered}), passed=("PASS", {gap}), other=("FAIL", set()))
        with patch.object(checks.acceptance_gate, "baseline", return_value=history):
            self.assertEqual(checks.failure_coverage(entries, history), (9, 10, 1))
            checks.check_floors(groups)
            history["again"] = ("FAIL", {gap})
            with self.assertRaisesRegex(ValueError, "9/11"):
                checks.check_floors(groups)
            entries[gap] = ("go", "example", "TestFixed")
            self.assertEqual(checks.failure_coverage(entries, history), (11, 11, 1))
            checks.check_floors(groups)

    def test_summary_keeps_shortfalls_separate_and_rounds_up(self):
        groups = checks.inventory()
        groups["acceptance"] = {str(i): ("web" if i < 9 else "-", "", "") for i in range(11)}
        result = io.StringIO()
        with redirect_stdout(result):
            checks.summary(groups)
        self.assertIn("| 验收缺陷 | 9 | 11 | 81.8% | 2 |", result.getvalue())
        self.assertNotIn("附加断言", result.getvalue())
        self.assertIn("2 个没有历史失败记录", result.getvalue())

    def test_acceptance_mode_cannot_silently_skip_on_a_typo_or_missing_report(self):
        for value in ("yes", "1", "true ", "FALSE ", "ture"):
            with self.subTest(value=value), self.assertRaisesRegex(ValueError, "CSCAN_REQUIRE_ACCEPTANCE"):
                checks.acceptance_mode(value, False)
        with self.assertRaisesRegex(ValueError, "缺少"):
            checks.acceptance_mode("true", False)
        for value in ("", "false", "FALSE"):
            self.assertIn("未接入", checks.acceptance_mode(value, False))
        for value in ("", "false", "TRUE"):
            self.assertIn("独立验收", checks.acceptance_mode(value, True))

    def test_summary_counts_shared_failure_rows_once(self):
        groups = checks.inventory()
        groups["acceptance"] = {key: ("-", "-", "-") for key in ("first", "second", "third")}
        history = {"a": ("FAIL", {"first", "second"}), "b": ("PASS", {"third"})}
        result = io.StringIO()
        with patch.object(checks.acceptance_gate, "baseline", return_value=history), redirect_stdout(result):
            checks.summary(groups)
        self.assertIn("3 个验收缺陷关联 1 条失败记录", result.getvalue())
        self.assertIn("2 个只有共享记录，1 个没有历史失败记录", result.getvalue())
        self.assertIn("0 个缺陷有单独记录", result.getvalue())

    def test_a_different_incident_cannot_replace_existing_coverage(self):
        previous = {"go": "old\tfailure\tgo\tapi\tTestBefore"}
        groups = {"local": {"new": ("go", "api", "TestAfter")}}
        with self.assertRaises(ValueError):
            checks.compare_catalog(groups, previous)
        groups["local"]["old"] = ("-", "-", "-")
        with self.assertRaises(ValueError):
            checks.compare_catalog(groups, previous)
        groups["local"]["old"] = ("web", "web/src/tests/example.test.js", "another test")
        checks.compare_catalog(groups, previous)
        groups["local"]["old"] = ("static", "go", "gofmt")
        with self.assertRaises(ValueError):
            checks.compare_catalog(groups, previous)
        with self.assertRaises(ValueError):
            checks.compare_catalog(groups, {"go": "old\tfailure\tstatic\tgo\tvet"})
        checks.compare_catalog(groups, {"go": "old\tfailure\tstatic\tgo\tgofmt"})
        checks.compare_catalog(groups, {"go": "old\tfailure\t-\t-\t-"})

    def test_parameterized_scenarios_cannot_silently_shrink(self):
        checks.compare_catalog({}, {"variants": '{"D-128": 6}'})
        for value in ('{"D-128": 7}', '{"removed": 3}', '{"x": 2, "x": 2}', '{}',
                      '{"D-128": true}', '{"D-128": 1}', '{"D-128": 2.5}'):
            with self.subTest(value=value), self.assertRaises(ValueError):
                checks.compare_catalog({}, {"variants": value})

    def test_unrelated_cases_cannot_reuse_one_check_to_hit_the_threshold(self):
        groups = checks.inventory()
        previous = {name: (checks.CATALOG / f"{name}.tsv").read_text(encoding="utf-8")
                    for name in checks.GROUPS["acceptance"]}
        checks.compare_catalog(groups, previous)
        for binding in (groups["acceptance"]["D-241"], ("static", "web", "lint")):
            changed = deepcopy(groups)
            for key, row in changed["acceptance"].items():
                if row[0] == "-":
                    changed["acceptance"][key] = binding
            with self.assertRaisesRegex(ValueError, "重复绑定"):
                checks.compare_catalog(changed, previous)
        cases = {"first": ("web", "example", "same"), "second": ("web", "example", "title")}
        with self.assertRaisesRegex(ValueError, "重复绑定"):
            checks.verify(cases, "web", [("example", "same title")])
        self.assertFalse(checks.verify(cases, "web", [("example", "same"), ("example", "title")]))

    def test_reusing_a_subset_of_parameterized_cases_is_also_sharing(self):
        for suite in ("web", "e2e"):
            cases = {"first": (suite, "file", "result"), "second": (suite, "file", "error")}
            for names in (["result ok", "result error"], ["result ok", "result error", "other error"]):
                with self.subTest(suite=suite, names=names), self.assertRaisesRegex(ValueError, "重复绑定"):
                    checks.verify(cases, suite, [("file", name) for name in names])

    def test_related_assertions_cannot_point_back_to_their_primary(self):
        row = ("web", "file", "result")
        groups = {"local": {"id": row}, "review": {"other": row}, "related": {"id/more": row}}
        with self.assertRaisesRegex(ValueError, "重复绑定"):
            checks.compare_catalog(groups, {})
        groups["related"]["id/more"] = ("web", "file", "failure")
        checks.compare_catalog(groups, {})
        with self.assertRaisesRegex(ValueError, "重复绑定"):
            checks.verify_run(groups, "web", [("file", "result failure")])
        with redirect_stdout(io.StringIO()):
            self.assertFalse(checks.verify_run(groups, "web", [("file", "result"), ("file", "failure")]))

    def test_suite_reports_cannot_omit_entire_files_even_without_a_mapping(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            for suite, directory, names in (
                ("web", "web/src", ["tests/first.spec.mjs", "nested/second.test.tsx"]),
                ("e2e", "web/e2e", ["first.spec.js", "nested/second.test.ts"]),
            ):
                with self.subTest(suite=suite):
                    tests = [(f"{directory}/{name}", "example") for name in names]
                    for file, _ in tests:
                        (root / file).parent.mkdir(parents=True, exist_ok=True)
                        (root / file).touch()
                    (root / directory / "helper.js").touch()
                    checks.check_files(suite, tests, root)
                    for invalid in (tests[:-1], tests + [("web/unrelated.test.js", "other")]):
                        with self.assertRaises(ValueError):
                            checks.check_files(suite, invalid, root)

    def test_empty_or_unrelated_coverage_does_not_count(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            source = root / "web/src/Entry.vue"
            test = root / "web/src/tests/Entry.test.js"
            test.parent.mkdir(parents=True)
            test.touch()
            source.touch()

            def report(file, count=1):
                location = {"start": {"line": 1, "column": 0}, "end": {"line": 1, "column": None}}
                return {str(file): {"path": str(file), "s": {"0": count}, "statementMap": {"0": location}}}

            with redirect_stdout(io.StringIO()):
                checks.check_coverage(report(source), root)
            mismatch = report(source)
            mismatch[str(source)]["statementMap"] = {}
            empty = report(source)
            empty[str(source)]["statementMap"]["0"] = {}
            malformed = report(source)
            malformed[str(source)]["statementMap"]["0"]["start"]["line"] = True
            for invalid in ([], {}, mismatch, empty, malformed, report(test), report(root / "web/src/missing.js"),
                            report(source, 0), report(source, -1), report(source, True)):
                with self.assertRaises(ValueError):
                    checks.check_coverage(invalid, root)

    def test_original_evidence_identity_status_and_links_are_retained(self):
        original = checks.acceptance_gate.HISTORY.read_text(encoding="utf-8")
        checks.compare_catalog({}, {"acceptance-cases": original})
        row = "eng-go\tENG-GO-05\tFAIL\tD-305"
        self.assertIn(row, original)
        for change in ("eng-go\tmissing-case\tFAIL\tD-305", "eng-go\tENG-GO-05\tPASS\tD-305",
                       row + ",D-306", "eng-go\tENG-GO-05\tFAIL\t-", None):
            history = original.replace(row, change) if change else original.replace(row + "\n", "")
            with self.subTest(change=change), self.assertRaises(ValueError):
                checks.compare_catalog({}, {"acceptance-cases": history})

    def test_go_requires_exact_package_and_subtest(self):
        cases = {"x": ("go", "internal/model", "TestCount/zero")}
        for evidence in (("cscan/api", "TestCount/zero"), ("cscan/internal/model", "TestCount"),
                         ("cscan/internal/model", "TestCount/zero2")):
            with redirect_stderr(io.StringIO()):
                self.assertEqual(checks.verify(cases, "go", {evidence}), ["x"])
        self.assertFalse(checks.verify(cases, "go", {("cscan/internal/model", "TestCount/zero")}))

    def test_vitest_requires_real_assertions_and_matching_file(self):
        path = "web/src/tests/SettingsFlows.test.js"
        case = {"fullName": "save rejects an empty receipt 0", "status": "passed", "failureMessages": []}
        file = {"name": str(checks.ROOT / path), "assertionResults": [case], "status": "passed"}
        report = {"testResults": [file], "success": True, "numTotalTests": 1,
                  "numPassedTests": 1, "numFailedTests": 0, "numPendingTests": 0, "numTodoTests": 0,
                  "numFailedTestSuites": 0, "numPendingTestSuites": 0}
        tests = checks.vitest(report)
        self.assertFalse(checks.verify({"x": ("web", path, "empty receipt")}, "web", tests))
        with redirect_stderr(io.StringIO()):
            self.assertEqual(checks.verify({"x": ("web", "other.js", "empty receipt")}, "web", tests), ["x"])
            cases = {"108e173": ("web", path, "empty receipt")}
            self.assertEqual(checks.verify(cases, "web", tests), ["108e173"])
        self.assertFalse(checks.verify(cases, "web", [(path, f"empty receipt {i}") for i in range(6)]))
        with redirect_stderr(io.StringIO()):
            self.assertEqual(checks.verify(cases, "web", [(path, "empty receipt 0")] * 6), ["108e173"])
        with self.assertRaises(ValueError):
            checks.vitest({**report, "numPendingTests": 1})
        with self.assertRaises(ValueError):
            checks.vitest({**report, "testResults": [file, file], "numTotalTests": 2, "numPassedTests": 2})
        for messages in (["first attempt failed"], None):
            case["failureMessages"] = messages
            with self.assertRaises(ValueError):
                checks.vitest(report)
        case["failureMessages"] = []
        for status in ("pending", "skipped", "todo", "failed"):
            case["status"] = status
            with self.assertRaises(ValueError):
                checks.vitest(report)
        file["assertionResults"] = []
        with self.assertRaises(ValueError):
            checks.vitest(report)

    def test_nested_playwright_rejects_skips_retries_and_expected_failures(self):
        passed = {"status": "passed", "retry": 0, "errors": []}
        test = {"status": "expected", "expectedStatus": "passed", "results": [passed]}
        spec = {"title": "inventory", "file": "inventory.spec.js", "tests": [test]}
        report = {
            "suites": [{"specs": [], "suites": [{"specs": [spec]}]}],
            "stats": {"expected": 1, "unexpected": 0, "skipped": 0, "flaky": 0},
            "errors": [],
        }
        self.assertEqual(checks.playwright(report), [("web/e2e/inventory.spec.js", "inventory")])
        for update in ({"status": "skipped"}, {"expectedStatus": "failed"}, {"results": []},
                       {"results": [{**passed, "retry": 1}]}, {"results": [{**passed, "retry": False}]},
                       {"results": [{**passed, "errors": [{}]}]},
                       {"results": [{"status": "failed"}, {"status": "passed"}]}):
            spec["tests"] = [{**test, **update}]
            with self.assertRaises(ValueError):
                checks.playwright(report)

    def test_development_ports_must_all_be_local(self):
        config = {"services": {
            "redis": {"ports": [{"host_ip": "::1", "target": 6379, "protocol": "tcp"}]},
            "mongodb": {"ports": [{"host_ip": "127.0.0.1", "target": 27017, "protocol": "tcp"}]},
        }}
        check_compose.check_development(config)
        for host in (None, "", "0.0.0.0", "::", "192.0.2.1", "127.0.0.1.invalid"):
            extra = {"target": 6379, "protocol": "tcp"}
            if host is not None:
                extra["host_ip"] = host
            with self.subTest(host=host), self.assertRaisesRegex(ValueError, "回环地址"):
                check_compose.check_development({"services": {**config["services"], "extra": {"ports": [extra]}}})
        for change in ({"network_mode": "host"}, {"ports": []}, {"ports": [
                {"host_ip": "127.0.0.1", "target": 6379, "protocol": "udp"}]}):
            with self.assertRaises(ValueError):
                check_compose.check_development({"services": {**config["services"], "redis": change}})

    def test_console_exposure(self):
        config = {
            "services": {
                "edge": {"networks": {"front": None, "link": None}, "ports": [
                    {"host_ip": "127.0.0.1", "target": 8080, "protocol": "tcp", "published": "5555"}]},
                "console": {"networks": {"link": None, "private": None}},
                "db": {"networks": {"private": None}},
                "cache": {"networks": {"private": None}},
            },
            "networks": {"front": {}, "link": {"internal": True}, "private": {"internal": True}},
        }
        check_compose.check_console(config)
        for service, change in (("edge", {"ports": [{"target": 8080, "protocol": "tcp"}]}),
                                ("db", {"network_mode": "host"}),
                                ("console", {"networks": {"front": {}}}),
                                ("cache", {"networks": {"link": {}}}),
                                ("db", {"ports": config["services"]["edge"]["ports"]})):
            unsafe = deepcopy(config)
            unsafe["services"][service].update(change)
            with self.assertRaises(ValueError):
                check_compose.check_console(unsafe)

    def test_every_service_needs_bounded_logs(self):
        good = {"logging": {"driver": "json-file", "options": {"max-size": "10m", "max-file": "3"}}}
        check_compose.check_rotation({"services": {"one": good}})
        for options in ({}, {"max-size": "-1", "max-file": "2"}, {"max-size": "1g", "max-file": "0"}):
            other = {"logging": {"driver": "json-file", "options": options}}
            with self.assertRaises(ValueError):
                check_compose.check_rotation({"services": {"one": good, "two": other}})

    def test_queue_storage_must_survive_a_replacement_container(self):
        volume = {"type": "volume", "source": "logs", "target": "/app/log"}
        named = {"logs": {}}
        check_compose.check_queue_storage({"volumes": [volume]}, named)
        for mounts in ([], [{**volume, "read_only": True}], [{**volume, "type": "tmpfs"}],
                       [{**volume, "source": "missing"}], [{**volume, "target": "/log"}],
                       [volume, {"type": "tmpfs", "target": "/app/log/result_queue"}]):
            with self.subTest(mounts=mounts), self.assertRaises(ValueError):
                check_compose.check_queue_storage({"volumes": mounts}, named)
        with self.assertRaises(ValueError):
            check_compose.check_queue_storage({"volumes": [volume], "working_dir": "/"}, named)
        for tmpfs in ("/app/log", ["/app/log/result_queue:mode=770"]):
            with self.assertRaises(ValueError):
                check_compose.check_queue_storage({"volumes": [volume], "tmpfs": tmpfs}, named)
        with self.assertRaisesRegex(ValueError, "cscan-worker"):
            check_compose.check_production({"services": {"renamed": {}}})

    def test_mongo_limits_use_effective_values(self):
        limits = {"memory": str(2 * 1024**3)}
        db = {"deploy": {"resources": {"limits": limits}}, "ulimits": {"nofile": 64000}}
        config = {"services": {"mongodb": db}}
        check_compose.check_mongo(config, 2)
        with self.assertRaisesRegex(ValueError, "4G"):
            check_compose.check_mongo(config, 4)
        limits["memory"] = 4 * 1024**3
        db["ulimits"]["nofile"] = {"soft": 64000, "hard": 65536}
        check_compose.check_mongo(config, 4)
        for nofile in (1024, {"soft": 64000, "hard": 63000}, {"soft": 32, "hard": 64000}):
            db["ulimits"]["nofile"] = nofile
            with self.assertRaisesRegex(ValueError, "文件描述符"):
                check_compose.check_mongo(config, 4)

    def test_redirect_tracks_published_port(self):
        ports = [{"target": 80, "protocol": "tcp", "published": "3000"},
                 {"target": 443, "protocol": "tcp", "published": "7777"}]
        config = {"services": {"cscan-web": {"ports": ports}}}
        check_compose.check_redirect(config, checks.ROOT)
        ports[1]["published"] = "9999"
        with self.assertRaises(ValueError):
            check_compose.check_redirect(config, checks.ROOT)
