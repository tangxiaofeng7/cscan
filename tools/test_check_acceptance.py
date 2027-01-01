import csv
import io
import json
import os
import struct
import subprocess
import sys
import tempfile
import unittest
import zipfile
import zlib
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path
from unittest import mock

if __package__:
    from . import check_acceptance as checker
else:
    import check_acceptance as checker


class AcceptanceCheckTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.run_dir = Path(directory.name) / "run"
        self.file = self.run_dir / "logs" / "one.log"
        self.file.parent.mkdir(parents=True)
        self.file.write_text("fixture", encoding="utf8")

    def write_cases(self, source, *rows):
        table = self.run_dir / "evidence" / source / "cases.csv"
        table.parent.mkdir(parents=True, exist_ok=True)
        with table.open("w", encoding="utf-8-sig", newline="") as stream:
            writer = csv.writer(stream)
            writer.writerow(["功能编号", "验收状态", "证据位置", "实际结果", "缺陷编号"])
            writer.writerows(rows)
        return table

    def check(self, code, *args):
        result = subprocess.run(
            [sys.executable, "-X", "utf8", str(Path(__file__).with_name("check_acceptance.py")),
             str(self.run_dir), *args],
            capture_output=True, encoding="utf8", timeout=15,
        )
        self.assertEqual(result.returncode, code, result.stderr)
        self.assertNotIn("Traceback", result.stderr)
        return result.stdout + result.stderr

    def test_missing_reference_blocks_until_restored(self):
        table = self.write_cases("ui", ["A", "PASS", "logs/one.log；logs/two.log", "ok", ""])
        original = table.read_bytes()
        output = self.check(1)
        self.assertIn("排除 PASS ui/A", output)
        self.assertIn("证据路径有效 PASS 0", output)
        self.assertIn("第 2 项", output)
        self.assertNotIn("two.log", output)
        self.file.with_name("two.log").write_text("restored", encoding="utf8")
        self.assertIn("证据路径有效 PASS 1", self.check(0))
        self.assertEqual(table.read_bytes(), original)

    def test_scope_and_references(self):
        row = ["A", "PASS", "logs/one.log#0;logs/one.log（复核）\nlogs/*.log", "ok", ""]
        self.write_cases("ui", row, ["B", "FAIL", "logs/one.log:1", "failed", "D1"])
        self.write_cases("api", row, ["C", "NOT_TESTED", "", "", ""])
        self.assertIn("证据路径有效 PASS 2", self.check(0))
        self.write_cases("api", row, row)
        output = self.check(1)
        self.assertIn("证据路径有效 PASS 1", output)
        self.assertIn("排除 PASS 2", output)

    def test_cross_source_manifest_cannot_be_evidence(self):
        self.write_cases("api", ["A", "PASS", "logs/one.log", "ok", ""])
        self.write_cases("ui", ["B", "PASS", "evidence/api/cases.csv", "ok", ""],
                         ["C", "FAIL", "evidence/api/*.csv", "failed", "D1"])
        result = self.check(1)
        self.assertIn("证据路径有效 PASS 1", result)
        self.assertIn("排除 PASS ui/B", result)
        self.assertIn("证据路径有效 FAIL 0", result)

    def test_hardlink_to_another_manifest_cannot_be_evidence(self):
        other = self.write_cases("api", ["A", "PASS", "logs/one.log", "ok", ""])
        try:
            os.link(other, self.file.with_name("alias.log"))
        except OSError:
            self.skipTest("test volume does not support hard links")
        self.write_cases("ui", ["B", "PASS", "logs/alias.log#L1", "ok", ""],
                         ["C", "PASS", "logs/*.log", "ok", ""])
        self.assertIn("排除 PASS 2", self.check(1))

    def test_acceptance_gate_replays_original_failure_statuses(self):
        gate = checker.acceptance_gate
        cases = gate.baseline()
        statuses = {key: row[0] for key, row in cases.items()}
        missing, rejected, defects = gate.evaluate(cases, statuses)
        self.assertFalse(missing)
        self.assertGreaterEqual(len(rejected), 583)
        confirmed = {f"D-{n:03}" for n in range(1, 312) if n not in (168, 307)}
        catalog = set.union(*(ids for _, ids in cases.values()))
        self.assertTrue(confirmed <= catalog)
        self.assertTrue(confirmed - defects <= {"D-186", "D-193", "D-196", "D-304"})
        self.assertGreaterEqual(10 * len(defects & confirmed), 9 * len(confirmed))

    def test_ci_summary_rejects_each_historical_case_in_isolation(self):
        gate = checker.acceptance_gate
        revision = "b" * 40
        (self.run_dir / "revision.txt").write_text(revision, encoding="ascii")
        # Read the sanitized roster independently of the gate's parser. Never
        # copy historical evidence, descriptions or labels into the run.
        expected = {}
        by_source = {}
        with gate.HISTORY.open(encoding="utf-8", newline="") as stream:
            for source, case, status, labels in csv.reader(stream, delimiter="\t"):
                key = f"{source}/{case}"
                self.assertNotIn(key, expected)
                expected[key] = (status, set() if labels == "-" else set(labels.split(",")))
                by_source.setdefault(source, []).append([
                    case, status, f"logs/one.log#L{len(expected)}", "synthetic result",
                    "D-999" if status == "FAIL" else "",
                ])
        self.file.write_text("fixture\n" * len(expected), encoding="utf-8")
        for source, rows in by_source.items():
            self.write_cases(source, *rows)
        result = self.run_dir / "history.json"
        self.check(1, "--ci-summary", str(result))
        report = result.read_text(encoding="utf-8")
        self.assertNotIn("D-999", report)
        statuses = dict(json.loads(report)["results"])
        self.assertEqual(statuses, {key: status for key, (status, _) in expected.items()})

        # Exercise the same entry point and environment as the Actions job.
        def run_ci(raw, code):
            run = subprocess.run(
                [sys.executable, "-X", "utf8", gate.__file__],
                env={**os.environ, "GITHUB_SHA": revision, "ACCEPTANCE_REPORT": raw},
                capture_output=True, encoding="utf-8", timeout=15,
            )
            self.assertEqual(run.returncode, code, run.stderr)
            return run.stderr.splitlines()

        rejected = run_ci(report, 1)
        self.assertCountEqual(rejected, [
            " ".join([key, "未通过", *sorted(ids)])
            for key, (status, ids) in expected.items() if status == "FAIL"
        ])
        clean = dict.fromkeys(statuses, "PASS")
        self.assertEqual(run_ci(gate.summary(revision, clean), 0), [])

        # Isolate every row in memory. A second failure must not mask one
        # silently ignored case. Only original single-defect failures count
        # towards the independent evidence floor, never PASS or shared rows.
        independent = set()
        for key, (status, ids) in expected.items():
            with self.subTest(case=key):
                raw = gate.summary(revision, {**clean, key: "FAIL"})
                errors = io.StringIO()
                with redirect_stdout(io.StringIO()), redirect_stderr(errors):
                    self.assertEqual(gate.verify_summary(raw, revision), 1)
                self.assertEqual(errors.getvalue().split(), [key, "未通过", *sorted(ids)])
                if status == "FAIL" and len(ids) == 1:
                    independent.update(ids)
        self.assertGreaterEqual(len(independent), 271)

    def test_ci_gate_requires_clean_evidence_and_bound_revision(self):
        gate = checker.acceptance_gate
        revision = "a" * 40
        (self.run_dir / "revision.txt").write_text(revision, encoding="ascii")
        result = self.run_dir / "summary.json"
        by_source = {}
        for key in gate.baseline():
            source, case = key.split("/")
            by_source.setdefault(source, []).append([case, "PASS", "logs/one.log", "private-value", ""])
        for source, rows in by_source.items():
            self.write_cases(source, *rows)
        self.check(0, "--ci-summary", str(result))
        report = result.read_text(encoding="utf-8")
        self.assertNotIn("private-value", report)
        self.assertNotIn("one.log", report)
        self.assertLessEqual(len(report.encode("utf-8")), 48 * 1024)
        with redirect_stdout(io.StringIO()), redirect_stderr(io.StringIO()):
            self.assertEqual(gate.verify_summary(report, revision), 0)
            with self.assertRaises(ValueError):
                gate.verify_summary(report, "b" * 40)
            for invalid_report in ('{"otherFailures":1,' + report[1:],
                                   json.dumps({**json.loads(report), "results": [{"a": 1, "b": 2}]}),
                                   json.dumps({**json.loads(report), "results": {}})):
                with self.assertRaises(ValueError):
                    gate.verify_summary(invalid_report, revision)
            data = json.loads(report)
            entry = data["results"].pop()
            self.assertEqual(gate.verify_summary(json.dumps(data), revision), 1)
            data["results"].append(entry)
            for status in ("FAIL", "BLOCKED", "N/A", "NOT_TESTED", "pass", None):
                entry[1] = status
                self.assertEqual(gate.verify_summary(json.dumps(data), revision), 1)
            data["results"].append(entry)
            with self.assertRaises(ValueError):
                gate.verify_summary(json.dumps(data), revision)
        self.write_cases("new", ["case", "FAIL", "logs/one.log", "private-value", "D-999"])
        self.assertIn("其他失败 1", self.check(1, "--regressions"))
        self.file.unlink()
        invalid = self.run_dir / "invalid.json"
        self.check(1, "--ci-summary", str(invalid))
        self.assertFalse(invalid.exists())

    def test_extra_expected_cases_must_pass_in_regression_mode(self):
        gate = checker.acceptance_gate
        revision = "d" * 40
        (self.run_dir / "revision.txt").write_text(revision, encoding="ascii")
        output = self.run_dir / "summary.json"
        roster = self.run_dir.parent / "expected.csv"
        roster.write_text("来源,功能编号\nadditional,one\n", encoding="utf-8")
        self.write_cases("history", ["item", "PASS", "logs/one.log", "result", ""])
        with mock.patch.object(gate, "baseline", return_value={"history/item": ("FAIL", {"D-001"})}):
            for status in ("BLOCKED", "NOT_TESTED", "N/A"):
                with self.subTest(status=status), redirect_stdout(io.StringIO()), redirect_stderr(io.StringIO()):
                    self.write_cases("additional", ["one", status, "", "pending", ""])
                    self.assertEqual(checker.check(self.run_dir, [], roster), 0)
                    self.assertEqual(checker.check(self.run_dir, [], roster, regressions=True), 1)
                    self.assertEqual(checker.check(self.run_dir, [], roster, ci_summary=output), 1)
                    self.assertFalse(output.exists())
            self.write_cases("additional", ["one", "PASS", "logs/one.log", "result", ""])
            with redirect_stdout(io.StringIO()):
                self.assertEqual(checker.check(self.run_dir, [], roster, ci_summary=output), 0)
            self.assertNotIn("additional", output.read_text(encoding="utf-8"))

    def test_revision_marker_is_not_evidence(self):
        (self.run_dir / "revision.txt").write_text("a" * 40, encoding="ascii")
        self.write_cases("ui", ["A", "PASS", "revision.txt", "ok", ""])
        result = self.run_dir / "result.json"
        self.assertIn("排除 PASS ui/A", self.check(1, "--ci-summary", str(result)))
        self.assertFalse(result.exists())

    def test_valid_text_anchors_and_legacy_indices(self):
        self.file.write_bytes(("首行\r\n\r\n三\r" + "x\n" * 8 + "尾行").encode("utf-8-sig"))
        refs = ["#L12", "#L1-L3", "#L2-L2", "#L9-12", "#L12（备注）",
                "#0", "#999", "#3-999", ":12"]
        self.write_cases("ui", ["A", "PASS", ";".join("logs/one.log" + s for s in refs), "ok", ""])
        self.assertIn("证据路径有效 PASS 1", self.check(0))

    def test_empty_reversed_or_out_of_bounds_line_anchors(self):
        self.file.write_bytes(b"first\r\nlast\n")
        self.file.with_name("empty.txt").write_bytes(b"")
        refs = ["logs/one.log#L0", "logs/one.log#L2-L1", "logs/one.log#L3",
                "logs/one.log#L1-L3", "logs/one.log#L1-3", "logs/empty.txt#L1"]
        self.write_cases("ui", *[[str(i), "PASS", ref, "ok", ""] for i, ref in enumerate(refs)])
        self.assertIn(f"排除 PASS {len(refs)}", self.check(1))

    def test_each_glob_match_must_include_the_claimed_line(self):
        self.file.with_name("two.log").write_bytes(b"one\ntwo")
        self.write_cases("ui", ["A", "PASS", "logs/*.log#L1-L2", "ok", ""])
        self.assertIn("排除 PASS ui/A", self.check(1))

    def test_untrusted_evidence_is_never_echoed(self):
        marker = "FICTIONAL_PRIVATE_FIELD"
        self.write_cases("ui", ["A", "FAIL", f"logs/one.log；{marker}=fiction\nlogs/{marker}#L3",
                                "failed", "D1"])
        output = self.check(1)
        self.assertNotIn(marker, output)
        self.assertIn("ui/A (cases.csv:3)", output)
        self.assertIn("第 2 项", output)
        self.assertIn("第 3 项", output)

    def test_reject_empty_outside_and_invalid_paths(self):
        outside = self.run_dir.parent / "outside.log"
        outside.write_text("outside", encoding="utf8")
        self.file.write_bytes(b"")
        for name in ("", "logs/one.log", "logs", "../outside.log", str(outside),
                     "logs/absent*.log", r"C:\temp\outside.log", r"\\server\share\file"):
            with self.subTest(name=name):
                self.write_cases("ui", ["A", "PASS", name, "ok", ""])
                self.assertIn("排除 PASS ui/A", self.check(1))

    def test_missing_or_malformed_manifest(self):
        self.check(1)
        table = self.write_cases("ui")
        self.check(1)
        table.write_text("功能编号\nA\n", encoding="utf8")
        self.check(1)
        for row in (["A", "PASS"], ["A", "OTHER", "", "", ""],
                    ["A", "FAIL", "logs/one.log", "failed", ""],
                    ["A", "FAIL", "logs/missing.log", "failed", "D1"]):
            with self.subTest(row=row):
                self.write_cases("ui", row)
                self.check(1)
        self.write_cases("ui", ["A", "PASS", "logs/one.log", "ok", ""])
        self.assertIn("api: 缺少 cases.csv", self.check(1, "--require-source", "api"))

    def test_reference_must_name_a_file_even_in_a_list(self):
        for missing in ("#0", ":12", "#L3-L5", "（待补）", "logs/one.log/", "evidence/ui/cases.csv"):
            with self.subTest(missing=missing):
                self.write_cases("ui", ["A", "PASS", f"logs/one.log；{missing}", "ok", ""])
                self.assertIn("排除 PASS ui/A", self.check(1))

    def test_manifest_and_proof_aliases_are_not_independent_evidence(self):
        row = ["A", "PASS", "logs/one.log", "ok", ""]
        table = self.write_cases("ui", row)
        linked = self.file.with_name("alias.log")
        try:
            linked.symlink_to(self.file)
        except OSError:
            self.skipTest("test host does not permit symbolic links")
        self.write_cases("ui", ["B", "PASS", "logs/alias.log", "ok", ""])
        self.assertIn("排除 PASS ui/B", self.check(1))
        self.write_cases("ui", row)
        alias = table.parents[1] / "other"
        alias.symlink_to(table.parent, target_is_directory=True)
        self.assertIn("证据路径有效 PASS 1", self.check(1, "--require-source", "other"))

    def test_required_cases_are_bound_to_their_source(self):
        expected = self.run_dir.parent / "expected.csv"
        expected.write_text("来源,功能编号\nui,A\nui,B\napi,A\n", encoding="utf-8-sig")
        args = ("--expected-cases", str(expected))
        a = ["A", "PASS", "logs/one.log", "ok", ""]
        b = ["B", "FAIL", "logs/one.log", "failed", "D1"]
        self.write_cases("api", a, b)
        self.assertIn("ui: 缺少 cases.csv", self.check(1, *args))
        self.write_cases("ui", a, ["C", *a[1:]])
        output = self.check(1, *args)
        self.assertIn("ui/B: 缺少预期用例", output)
        self.assertNotIn("api/B: 缺少", output)
        self.write_cases("ui", b, a)
        before = expected.read_bytes()
        result = self.check(0, *args)
        self.assertIn("证据路径有效 PASS 2", result)
        self.assertIn("证据路径有效 FAIL 2", result)
        self.assertEqual(expected.read_bytes(), before)
        self.assertIn("extra: 缺少 cases.csv", self.check(1, *args, "--require-source", "extra"))

    def test_invalid_expected_cases_fail_closed(self):
        self.write_cases("ui", ["A", "PASS", "logs/one.log", "ok", ""])
        expected = self.run_dir.parent / "expected.csv"
        for body in ("", "来源,功能编号\n", "来源,ID\nui,A", "来源,功能编号\nui,",
                     "来源,功能编号\nui,A\nui, A ", "来源,功能编号\nui,A,x",
                     "来源,功能编号\n, A", "来源,功能编号\nui", '来源,功能编号\nui,"A'):
            with self.subTest(body=body):
                expected.write_text(body, encoding="utf8")
                self.assertIn("验收校验失败", self.check(1, "--expected-cases", str(expected)))

    def test_roster_and_its_alias_cannot_prove_a_case(self):
        expected = self.run_dir / "expected.csv"
        expected.write_text("来源,功能编号\nui,A\n", encoding="utf8")
        self.write_cases("ui", ["A", "PASS", "expected.csv", "ok", ""])
        self.assertIn("排除 PASS ui/A", self.check(1, "--expected-cases", str(expected)))
        try:
            os.link(expected, self.file.with_name("alias.csv"))
        except OSError:
            self.skipTest("test volume does not support hard links")
        self.write_cases("ui", ["A", "PASS", "logs/alias.csv", "ok", ""])
        self.assertIn("排除 PASS ui/A", self.check(1, "--expected-cases", str(expected)))

    def test_sources_cannot_share_one_physical_manifest(self):
        source = self.write_cases("api", ["A", "PASS", "logs/one.log", "ok", ""])
        other = self.run_dir / "evidence" / "ui" / "cases.csv"
        other.parent.mkdir()
        try:
            os.link(source, other)
        except OSError:
            self.skipTest("test volume does not support hard links")
        self.assertIn("证据路径有效 PASS 0", self.check(1))

    def test_contentless_text_is_not_evidence(self):
        self.write_cases("ui", ["A", "PASS", "logs/one.log", "ok", ""])
        for data in (b" \t\r\n", b"\xef\xbb\xbf", b"\xff\xfe", b"\0" * 16,
                     "\u3000\n\t".encode("utf8"), (" " * 70000).encode("utf8")):
            with self.subTest(size=len(data)):
                self.file.write_bytes(data)
                self.assertIn("排除 PASS ui/A", self.check(1))
        self.file.write_bytes((" " * 70000 + "末尾有内容").encode("utf-16"))
        self.check(0)

    def test_braille_blanks_alone_are_not_evidence_or_keys(self):
        blank = " \u2800\u2060\u2800 "
        self.file.write_text(blank, encoding="utf8")
        self.file.with_suffix(".csv").write_text(f",{blank}\n", encoding="utf8")
        self.file.with_name("valid.log").write_text("⠁\u2800⠃", encoding="utf8")
        proof = ["PASS", "logs/valid.log", "⠁\u2800⠃", ""]
        self.write_cases("ui", [blank, *proof], ["L", "PASS", "logs/one.log", "已读", ""],
                         ["C", "PASS", "logs/one.csv", "已读", ""],
                         ["R", "PASS", "logs/valid.log", blank, ""],
                         ["D", "FAIL", "logs/valid.log", "失败", blank],
                         ["⠁\u2800⠃", *proof], ["⠁⠃", *proof])
        output = self.check(1)
        self.assertIn("排除 PASS 4", output)
        self.assertIn("证据路径有效 PASS 2", output)
        self.assertIn("证据路径有效 FAIL 0", output)
        roster = self.run_dir.parent / "expected.csv"
        roster.write_text(f"来源,功能编号\nui,{blank}\n", encoding="utf8")
        self.assertIn("预期清单第 2 行", self.check(1, "--expected-cases", str(roster)))

    def test_full_template_quality_rules(self):
        table = self.write_cases("ui")
        header = ["功能编号", "一级模块", "二级功能", "具体操作", "页面路径", "关联接口", "所需权限",
                  "测试方式", "预期结果", "实际结果", "验收状态", "证据位置", "缺陷编号"]

        def full(status, method, result, code):
            with table.open("w", encoding="utf8", newline="") as stream:
                csv.writer(stream).writerows([header, [
                    "A", "ui", "", "", "", "", "", method, "共一条", result, status,
                    "logs/one.log", "D1" if status == "FAIL" else ""]])
            return self.check(code)

        full("PASS", "单元测试（合成）＋实际文件内容核验", "共一条", 0)
        full("BLOCKED", "", "等待补件", 0)
        full("NOT_TESTED", "", "", 0)
        for status in ("BLOCKED", "N/A"):
            self.assertIn("未说明原因", full(status, "", "  ", 1))
        for status in ("PASS", "FAIL"):
            for method in ("", "未知方式", "单元测试+未知方式"):
                self.assertIn("测试方式", full(status, method, "共一条", 1))
            for result in ("符合预期。", "ok", "一致", "Pass."):
                self.assertIn("实际结果", full(status, "单元测试", result, 1))

    def test_incomplete_historical_template_cannot_fall_back_to_simple_form(self):
        table = self.write_cases("ui")
        with table.open("w", encoding="utf8", newline="") as stream:
            csv.writer(stream).writerows([
                ["功能编号", "一级模块", "二级功能", "具体操作", "页面路径", "关联接口", "所需权限",
                 "预期结果", "实际结果", "验收状态", "证据位置", "缺陷编号"],
                ["A", "ui", "", "", "", "", "", "共一条", "正常", "PASS", "logs/one.log", ""],
            ])
        self.assertIn("表头", self.check(1))

    def test_invalid_and_bounded_json(self):
        target = self.file.with_suffix(".json")
        self.write_cases("ui", ["A", "PASS", "logs/one.json", "ok", ""])
        for data in (b"{", b"\xff", b"NaN", b"{}{}", b"[" * 3000 + b"]" * 3000):
            target.write_bytes(data)
            self.assertIn("排除 PASS ui/A", self.check(1))
        target.write_bytes(b"\xef\xbb\xbf" + b'{"count":1}')
        self.check(0)
        target.write_bytes(b" " * (4 * 1024 * 1024) + b"{}")
        self.check(1)

    def test_json_go_event_stream_requires_valid_individual_events(self):
        target = self.file.with_suffix(".json")
        self.write_cases("ui", ["A", "PASS", "logs/one.json", "ok", ""])
        event = b'{"Time":"2026-01-01T00:00:00Z","Action":"start","Package":"example"}'
        target.write_bytes(event + b"\r\n" + event.replace(b"start", b"pass") + b"\n")
        self.check(0)
        for tail in (b"{}", b"{", event.replace(b"start", b"unknown"),
                     event.replace(b"Package", b"Column"), event + event):
            target.write_bytes(event + b"\n" + tail)
            self.check(1)

    def test_json_line_numbers_use_the_document_encoding(self):
        # U+2028 is part of the string. CR, LF and CRLF are physical newlines.
        rows = []
        for i, encoding in enumerate(("utf-8-sig", "utf-16-le", "utf-16-be", "utf-16",
                                      "utf-32", "utf-32-le", "utf-32-be")):
            target = self.file.with_name(f"proof{i}.json")
            target.write_bytes('{"title":"测试\u2028📝",\r\n\r"n":1}\n'.encode(encoding))
            rows.append([f"A{i}", "PASS", f"logs/{target.name}#L1-L3", "三行", ""])
        self.write_cases("ui", *rows)
        self.assertIn("证据路径有效 PASS 7", self.check(0))
        self.write_cases("ui", *[[key, state, ref.replace("L3", "L4"), result, defect]
                                  for key, state, ref, result, defect in rows])
        self.assertIn("排除 PASS 7", self.check(1))

    def test_json_event_lines_are_decoded_as_one_document(self):
        event = '{"Time":"t","Action":"start","Package":"测试"}'
        rows = []
        for i, encoding in enumerate(("utf-8", "utf-16", "utf-16-be", "utf-32-le", "utf-32-be")):
            target = self.file.with_name(f"events{i}.json")
            target.write_bytes((event + "\r\n" + event.replace("start", "pass") + "\n").encode(encoding))
            rows.append([str(i), "PASS", f"logs/{target.name}#L2", "结束事件", ""])
        self.write_cases("ui", *rows)
        self.assertIn("证据路径有效 PASS 5", self.check(0))

    def test_json_event_stream_rejects_encoding_change_after_newline(self):
        event = '{"Time":"t","Action":"pass","Package":"pkg"}'
        target = self.file.with_suffix(".json")
        self.write_cases("ui", ["A", "PASS", "logs/one.json", "已读", ""])
        for encoding in ("utf-8-sig", "utf-16-le", "utf-32-be"):
            with self.subTest(encoding=encoding):
                target.write_bytes((event + "\n").encode() + event.encode(encoding))
                self.assertIn("排除 PASS ui/A", self.check(1))

    def test_json_objects_cannot_repeat_decoded_keys(self):
        event = '{"Time":"2026-01-01T00:00:00Z","Action":"start","Package":"example"}'
        repeated = r'{"marker":"FAIL","\u006darker":"PASS"}'
        objects = '{"left":{"key":1},"right":{"key":2},"Key":3,"key":4}'
        cases = [
            ("plain.json", repeated),
            ("nested.json", '{"result":[' + repeated + ']}'),
            ("lines.jsonl", objects + "\n" + repeated + "\n"),
            ("events.json", event + "\n" + event.replace('"start"', '"fail","Action":"pass"')),
            ("objects.json", objects),
            ("records.jsonl", objects + "\n" + objects + "\n"),
            ("events-good.json", event + "\n" + event.replace("start", "pass")),
        ]
        rows = []
        for name, data in cases:
            self.file.with_name(name).write_text(data, encoding="utf8")
            rows.append([name, "PASS", "logs/" + name, "已读", ""])
        self.write_cases("ui", *rows)
        output = self.check(1)
        for name, _ in cases[:4]:
            self.assertIn("排除 PASS ui/" + name, output)
        self.assertIn("证据路径有效 PASS 3", output)
        self.assertNotIn("marker", output)

    def test_json_evidence_requires_unicode_scalars(self):
        # Real non-BMP characters and escaped pairs are ordinary Unicode. Neither
        # a lone surrogate escape nor a surrogate encoded as raw bytes is one.
        document = '{"name":"\U0001f31f","escaped":"\\ud83c\\udf1f"}'
        attachments = {
            "bad-high.json": b'{"value":"\xed\xa0\x80"}',
            "bad-low.json": b'{"value":"\xed\xbf\xbf"}',
            "bad-utf16.json": b'\xff\xfe' + '"'.encode("utf-16-le") + b'\x00\xd8"\x00',
            "bad-utf32.json": b'\x00\x00\xfe\xff' + b'\0\0\0"\0\0\xdc\0\0\0\0"',
            "bad-key.json": br'{"\ud800":true}',
            "bad-value.json": br'{"k":[null,"\udfff"]}',
            "bad-lines.jsonl": b'{}\n"\\udc00"\n',
            "bad-event.json": (b'{"Time":"t","Action":"start","Package":"p"}\n'
                               b'{"Time":"t","Action":"output","Package":"p","Output":"\\ud800"}'),
        }
        good = {f"good-{encoding}.json": document.encode(encoding)
                for encoding in ("utf-8", "utf-8-sig", "utf-16", "utf-16-be", "utf-32", "utf-32-le")}
        good.update({
            "lines.jsonl": (document + "\nnull\nfalse\n123\n").encode("utf-16"),
            "text.jsonl": '{"k":"中文"}\n'.encode("gb18030"),
            "literal.json": br'{"text":"\\ud800","nul":"\u0000","blank":"\u2800"}',
        })
        rows = []
        for index, (name, data) in enumerate({**attachments, **good}.items()):
            self.file.with_name(name).write_bytes(data)
            rows.append([str(index), "PASS", "logs/" + name, "已读取", ""])
        self.write_cases("ui", *rows)
        result = self.check(1)
        self.assertIn(f"证据路径有效 PASS {len(good)}，排除 PASS {len(attachments)}，", result)
        for index in range(len(attachments)):
            self.assertIn(f"排除 PASS ui/{index} (", result)
        self.assertNotIn("bad-", result)

    def test_go_event_required_fields_need_visible_text(self):
        event = '{"Time":"2026-01-01T00:00:00Z","Action":"start","Package":"example"}'
        invalid = [event.replace(value, replacement)
                   for value in ("2026-01-01T00:00:00Z", "example")
                   for replacement in (r"\u200b", r"\u034f", r"\u2800", r"\u0000", r"valid\ncontrol")]
        good = [event + "\n" + event.replace("example", "测试/⠁⠀⠃").replace("start", "pass"),
                r'{"Time":"\u200b","Action":"unknown","Package":"\u0000"}', "false"]
        rows = []
        for index, data in enumerate([event + "\n" + tail for tail in invalid] + good):
            name = f"record-{index}.json"
            self.file.with_name(name).write_text(data, encoding="utf8")
            rows.append([str(index), "PASS", "logs/" + name, "已读取", ""])
        self.write_cases("ui", *rows)
        result = self.check(1)
        self.assertIn(f"证据路径有效 PASS {len(good)}，排除 PASS {len(invalid)}，", result)
        self.assertNotIn("record-", result)

    def test_png_chunk_names_and_unknown_critical_chunks(self):
        # Insert between IHDR and IDAT, keeping lengths and CRCs valid.
        image = self.png(1, 1, 8, 0, 0, zlib.compress(b"\0\0"))
        rows = []
        chunks = [b"x1Ag", b"ab\xffg", b"QRST", b"vpAg", b"tEXt"]
        for index, kind in enumerate(chunks):
            data = b"note\0fixture"
            chunk = struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data))
            name = f"chunk{index}.png"
            self.file.with_name(name).write_bytes(image[:33] + chunk + image[33:])
            rows.append([str(index), "PASS", "logs/" + name, "已读", ""])
        self.write_cases("ui", *rows)
        output = self.check(1)
        self.assertIn("证据路径有效 PASS 2", output)
        for index in range(3):
            self.assertIn(f"排除 PASS ui/{index}", output)

    def test_png_envelope_and_crc(self):
        def chunk(tag, data):
            return (struct.pack(">I", len(data)) + tag + data
                    + struct.pack(">I", zlib.crc32(tag + data)))

        target = self.file.with_suffix(".png")
        self.write_cases("ui", ["A", "PASS", "logs/one.png", "ok", ""])
        header = b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", 1, 1, 8, 0, 0, 0, 0))
        end = chunk(b"IEND", b"")
        good = header + chunk(b"IDAT", zlib.compress(b"\x00\x00")) + end
        for data in (b"x", header + end, good[:-2], good[:-1] + b"\x00"):
            target.write_bytes(data)
            self.assertIn("排除 PASS ui/A", self.check(1))
        target.write_bytes(good)
        self.check(0)

    def test_xlsx_envelope_and_xml(self):
        target = self.file.with_suffix(".xlsx")
        self.write_cases("ui", ["A", "PASS", "logs/one.xlsx", "ok", ""])
        target.write_bytes(b"PK")
        self.check(1)
        for worksheet, code in ((None, 1), ("<worksheet>", 1), ("<sheet/>", 1),
                                ("<!DOCTYPE worksheet><worksheet/>", 1), ("<worksheet/>", 0)):
            with zipfile.ZipFile(target, "w", zipfile.ZIP_DEFLATED) as archive:
                archive.writestr("[Content_Types].xml", "<Types/>")
                archive.writestr("_rels/.rels", "<Relationships/>")
                archive.writestr("xl/workbook.xml", '<workbook xmlns:r="urn:relationships"><sheets>'
                                 '<sheet name="Data" sheetId="1" r:id="rId1"/></sheets></workbook>')
                archive.writestr("xl/_rels/workbook.xml.rels", '<Relationships><Relationship Id="rId1" '
                                 'Type="urn:test/worksheet" Target="worksheets/sheet1.xml"/></Relationships>')
                if worksheet:
                    archive.writestr("xl/worksheets/sheet1.xml", worksheet)
            self.check(code)
        with zipfile.ZipFile(target, "a") as archive:
            for index in range(2048):
                archive.writestr(f"extra/{index}", b"")
        self.check(1)

    def test_normalized_csv_header_and_custom_columns(self):
        target = self.write_cases("ui")
        def custom(extra, values):
            with target.open("w", encoding="utf-8-sig", newline="") as f:
                csv.writer(f).writerows([
                    ["功能编号", "验收状态", "实际结果", "缺陷编号", "证据位置", *extra],
                    ["A", "PASS", "已读取 1 行", "", "logs/one.log", *values],
                ])
        custom(["项目", "预期结果", "备注"], ["UI", "已读取 1 行", ""])
        self.check(0)
        for key in [" 验收状态 ", "\ufeff功能编号", " ", "实际\u200b结果"]:
            with self.subTest(key=key):
                custom([key], ["FAIL"])
                self.assertIn("表头", self.check(1))
        custom(["具体操作", "页面路径", "关联接口", "所需权限", "预期结果"], ["读", "", "", "", "1 行"])
        self.assertIn("表头", self.check(1))

    def test_invisible_cells_are_missing(self):
        for invisible in ("\ufeff", "\u200b", "\x00", " \u2060\u3000"):
            with self.subTest(value=repr(invisible)):
                self.write_cases("ui", [invisible, "PASS", "logs/one.log", "1 行", ""],
                                 ["B", "PASS", "logs/one.log", invisible, ""],
                                 ["C", "FAIL", "logs/one.log", "未读取", invisible])
                output = self.check(1)
                self.assertIn("排除 PASS 2", output)
                self.assertIn("证据路径有效 FAIL 0", output)
                self.assertIn("缺少实际结果", output)
                self.assertIn("缺陷编号", output)
        self.write_cases("ui", ["A", "PASS", "logs/one.log", "已读", ""],
                         ["\ufeffA", "PASS", "logs/one.log", "已读", ""])
        self.assertIn("排除 PASS 2", self.check(1))
        roster = self.run_dir.parent / "roster.csv"
        roster.write_text("来源,功能编号\nui,\u200b\n", encoding="utf8")
        self.assertIn("验收校验失败", self.check(1, "--expected-cases", str(roster)))

    def test_full_template_missing_expected_result(self):
        table = self.write_cases("ui")
        with table.open("w", encoding="utf8", newline="") as f:
            csv.writer(f).writerows([
                ["功能编号", "一级模块", "二级功能", "具体操作", "页面路径", "关联接口", "所需权限",
                 "测试方式", "预期结果", "实际结果", "验收状态", "证据位置", "缺陷编号"],
                ["A", "ui", "", "", "", "", "", "单元测试", "\ufeff", "共一条", "PASS", "logs/one.log", ""],
            ])
        self.assertIn("缺少预期结果", self.check(1))

    def test_anchored_text_encodings_and_corrupt_text(self):
        sample = "第一行\r\n第二行\r最后一行"
        for data in (sample.encode("utf-8-sig"), sample.encode("utf-16"), b"\xfe\xff"+sample.encode("utf-16-be"),
                     sample.encode("gb18030")):
            with self.subTest(prefix=data[:4]):
                self.file.write_bytes(data)
                self.write_cases("ui", ["A", "PASS", "logs/one.log#L1-L3", "ok", ""])
                self.check(0)
                self.write_cases("ui", ["A", "PASS", "logs/one.log#L4", "ok", ""])
                self.check(1)
        self.write_cases("ui", ["A", "PASS", "logs/one.log", "ok", ""])
        for data in (b"\xff\xfe\x81", b"\x81", b"\xef\xbb\xbf\xfe", b"\xfe\xff\x00", "\u200b".encode()):
            with self.subTest(data=data):
                self.file.write_bytes(data)
                self.assertIn("排除 PASS ui/A", self.check(1))

    def test_json_lines_and_csv_proof(self):
        for ext, good, bad in [
            ("jsonl", '{"result":1}\n{"note":"实测"}\n', ['{"ok":1}\n{', 'NaN\n', '{}\n\n{}', '{"a":true}{}']),
            ("csv", '项,值\r\n"行一\n行二","引号"""\n', ['项,值\n1,"截断', '项,值\n1,"a"x', ',,\n,\n', '\x00,\n']),
        ]:
            target = self.file.with_suffix("."+ext)
            ref = "logs/" + target.name
            for encoding in ["utf-8-sig", "gb18030", "utf-16"]:
                target.write_bytes(good.encode(encoding))
                self.write_cases("ui", ["A", "PASS", ref+"#L2", "ok", ""])
                self.check(0)
                self.write_cases("ui", ["A", "PASS", ref+"#L4", "ok", ""])
                self.check(1)
            self.write_cases("ui", ["A", "PASS", ref, "ok", ""])
            for value in bad:
                with self.subTest(ext=ext, value=value):
                    target.write_bytes(value.encode("utf8"))
                    self.assertIn("排除 PASS ui/A", self.check(1))
            target.write_bytes(b"1\n"+b" "*(8*1024*1024))
            self.check(1)

    def test_png_header_semantics(self):
        def chunk(kind, data):
            return struct.pack(">I", len(data))+kind+data+struct.pack(">I", zlib.crc32(kind+data))
        target = self.file.with_suffix(".png")
        self.write_cases("ui", ["A", "PASS", "logs/one.png", "ok", ""])
        def save(fields, data=zlib.compress(b"\x00\x00")):
            target.write_bytes(b"\x89PNG\r\n\x1a\n"+chunk(b"IHDR",struct.pack(">IIBBBBB", *fields))
                               +chunk(b"IDAT",data[:1])+chunk(b"IDAT",data[1:])+chunk(b"IEND",b""))
        good = (1, 1, 8, 0, 0, 0, 0)
        save(good)
        self.check(0)
        for index, value in enumerate([2**31, 0, 3, 1, 1, 2, 3]):
            with self.subTest(index=index):
                fields = list(good)
                fields[index] = value
                save(fields)
                self.check(1)
        save(good,b"NOT-ZLIB")
        self.check(1)

    def write_workbook(self, sheet, rels):
        target = self.file.with_suffix(".xlsx")
        with zipfile.ZipFile(target, "w", zipfile.ZIP_DEFLATED) as archive:
            archive.writestr("[Content_Types].xml", "<Types/>")
            archive.writestr("_rels/.rels", "<Relationships/>")
            archive.writestr("xl/workbook.xml", '<workbook xmlns:r="urn:relationships"><sheets>'
                             + sheet + '</sheets></workbook>')
            archive.writestr("xl/_rels/workbook.xml.rels", '<Relationships>' + rels + '</Relationships>')
            archive.writestr("xl/worksheets/sheet1.xml", "<worksheet/>")
        return target

    def test_xlsx_additional_parts(self):
        self.write_cases("ui", ["A", "PASS", "logs/one.xlsx", "ok", ""])
        sheet = '<sheet name="Data" sheetId="1" r:id="rId1"/>'
        link = '<Relationship Id="rId1" Type="urn:test/worksheet" Target="worksheets/sheet1.xml"/>'
        for name, data in [
            ("xl/sharedStrings.xml", "<sst>"),
            ("xl/sharedStrings.xml", "<worksheet/>"),
            ("xl/styles.xml", "<styleSheet>"),
            ("xl/styles.xml", "<sst/>"),
            ("xl/worksheets/_rels/sheet1.xml.rels", "<Relationships>"),
            ("xl/worksheets/_rels/sheet1.xml.rels", "<root/>"),
            ("docProps/custom.xml", "<!DOCTYPE custom><custom/>"),
            ("customXml/item1.XML", "<start>" + "x" * checker.CHUNK + "</end>"),
        ]:
            with self.subTest(name=name, payload=data[:20]):
                target = self.write_workbook(sheet, link)
                with zipfile.ZipFile(target, "a", zipfile.ZIP_DEFLATED) as archive:
                    archive.writestr(name, data)
                self.assertIn("排除 PASS ui/A", self.check(1))

    def test_xlsx_additional_parts_and_binary_crc(self):
        self.write_cases("ui", ["A", "PASS", "logs/one.xlsx", "ok", ""])
        target = self.write_workbook(
            '<sheet name="Data" sheetId="1" r:id="rId1"/>',
            '<Relationship Id="rId1" Type="urn:test/worksheet" Target="worksheets/sheet1.xml"/>')
        with zipfile.ZipFile(target, "a") as archive:
            archive.writestr("xl/sharedStrings.xml", '<sst xmlns="urn:sheet"><si><t>OK</t></si></sst>')
            archive.writestr("xl/styles.xml", "<styleSheet/>")
            archive.writestr("xl/worksheets/_rels/sheet1.xml.rels", "<Relationships/>")
            archive.writestr("docProps/custom.xml", "<custom/>")
            archive.writestr("xl/media/", b"")
            archive.writestr("xl/media/data.bin", b"0" * checker.CHUNK + b"original")
        self.check(0)
        data = target.read_bytes()
        self.assertEqual(data.count(b"original"), 1)
        target.write_bytes(data.replace(b"original", b"tampered"))
        self.assertIn("排除 PASS ui/A", self.check(1))

    def shared_workbook(self, cells, strings=None, *, first=False, second=None):
        """Write worksheets and a string table in either physical ZIP order."""
        target = self.file.with_suffix(".xlsx")
        parts = {"[Content_Types].xml": "<Types/>", "_rels/.rels": "<Relationships/>"}
        table = "xl/sharedStrings.xml"
        if first and strings is not None:
            parts[table] = strings
        rows = [cells] if second is None else [cells, second]
        sheets, links = [], []
        for i, row in enumerate(rows, 1):
            sheets.append(f'<sheet name="Page{i}" sheetId="{i}" r:id="r{i}"/>')
            links.append(f'<Relationship Id="r{i}" Type="urn:test/worksheet" Target="worksheets/sheet{i}.xml"/>')
            parts[f"xl/worksheets/sheet{i}.xml"] = (
                f'<worksheet xmlns="urn:sheet"><sheetData><row>{row}</row></sheetData></worksheet>')
        parts["xl/workbook.xml"] = ('<workbook xmlns:r="urn:relationships"><sheets>'
                                    + "".join(sheets) + "</sheets></workbook>")
        parts["xl/_rels/workbook.xml.rels"] = "<Relationships>" + "".join(links) + "</Relationships>"
        if not first and strings is not None:
            parts[table] = strings
        with zipfile.ZipFile(target, "w", zipfile.ZIP_DEFLATED) as archive:
            for part, data in parts.items():
                archive.writestr(part, data)
        return target

    def test_shared_string_references_require_real_entries(self):
        self.write_cases("ui", ["A", "PASS", "logs/one.xlsx", "ok", ""],
                         ["B", "FAIL", "logs/one.xlsx", "bad", "D1"])
        cell = '<c t="s"><v>0</v></c>'
        one = '<sst count="40" uniqueCount="40"><si><t>private-fixture</t></si></sst>'
        for index, table in [(0, None), (0, "<sst/>"), (1, one),
                             (0, "<sst><ext><si/></ext></sst>"),
                             (0, '<sst xmlns:x="urn:other"><x:si/></sst>')]:
            with self.subTest(index=index, table=table):
                self.shared_workbook(cell.replace("0", str(index)), table)
                output = self.check(1)
                self.assertIn("排除 PASS ui/A", output)
                self.assertIn("证据路径有效 FAIL 0", output)
                self.assertNotIn("private-fixture", output)

    def test_shared_string_bad_value_and_duplicate(self):
        self.write_cases("ui", ["A", "PASS", "logs/one.xlsx", "ok", ""])
        for value in ["-1", "0.0", "1e0", "0 0", "０", "x", "0</v><v>0", "<i>0</i>", "9" * checker.CHUNK]:
            with self.subTest(value=value[:20]):
                self.shared_workbook(f'<c t="s"><v>{value}</v></c>', "<sst><si><t>A</t></si></sst>")
                self.assertIn("排除 PASS ui/A", self.check(1))

    def test_shared_string_multisheet_order_and_chunking(self):
        self.write_cases("ui", ["A", "PASS", "logs/one.xlsx", "ok", ""])
        one = '<sst xmlns="urn:sheet" count="1"><si><t>A</t></si><si><r><t>B</t></r></si></sst>'
        good = '<c t="s"><v> 00&#49; </v></c><c t="s"><v>0</v></c>'
        bad = '<c t="s"><v>2</v></c>'
        for first in [False, True]:
            for left, right, code in [(good, good, 0), (bad, good, 1), (good, bad, 1)]:
                with self.subTest(first=first, left=left, right=right):
                    target = self.shared_workbook(left, one, first=first, second=right)
                    with mock.patch.object(checker, "CHUNK", 1):
                        self.assertEqual(checker.valid_content(target, target.stat().st_size, None), code == 0)

    def test_unrelated_cell_types_require_no_string_table(self):
        self.write_cases("ui", ["A", "PASS", "logs/one.xlsx", "ok", ""])
        self.shared_workbook('<c><v>50</v></c><c t="str"><f>1</f><v>text</v></c>'
                             '<c t="inlineStr"><is><t>name</t></is></c><c t="s" s="1"/>'
                             '<c t="s"><v/></c><c t="b"><v>1</v></c>')
        self.check(0)

    def test_workbook_sheet_binding(self):
        self.write_cases("ui", ["A", "PASS", "logs/one.xlsx", "ok", ""])
        sheet = '<sheet name="Sample" sheetId="1" r:id="rId1"/>'
        link = '<Relationship Id="rId1" Type="urn:test/worksheet" Target="worksheets/sheet1.xml"/>'
        second = '<sheet name="Second" sheetId="2" r:id="rId2"/>'
        other = link.replace("rId1", "rId2").replace('worksheets/', '/xl/worksheets/')
        for valid in (link, link.replace('worksheets/', '/xl/worksheets/')):
            self.write_workbook(sheet, valid)
            self.check(0)
        target = self.write_workbook(sheet + second, link + other.replace("sheet1", "sheet2"))
        with zipfile.ZipFile(target, "a") as archive:
            archive.writestr("xl/worksheets/sheet2.xml", "<worksheet/>")
        self.check(0)
        for missing, invalid in [("", link), (sheet, ""), (sheet, link.replace("rId1", "rId2")),
                                 (sheet + sheet, link), (sheet, link + link), (sheet + second, link + other),
                                 (sheet, link.replace("sheet1.xml", "sheet2.xml")),
                                 (sheet, link.replace('Id="', 'TargetMode="External" Id="'))]:
            with self.subTest(sheet=missing, rel=invalid):
                self.write_workbook(missing, invalid)
                self.check(1)

    def test_excel_sheet_name_collisions_ignore_case(self):
        self.write_cases("ui", ["A", "PASS", "logs/one.xlsx", "已读", ""])
        links = ''.join(f'<Relationship Id="r{i}" Type="urn:test/worksheet" '
                        f'Target="worksheets/sheet{i}.xml"/>' for i in (1, 2))
        for name, code in (("DATA", 1), ("dAtA", 1), ("Data 2", 0)):
            with self.subTest(name=name):
                sheets = '<sheet name="Data" sheetId="1" r:id="r1"/>'
                target = self.write_workbook(sheets + f'<sheet name="{name}" sheetId="2" r:id="r2"/>', links)
                with zipfile.ZipFile(target, "a") as archive:
                    archive.writestr("xl/worksheets/sheet2.xml", "<worksheet/>")
                self.check(code)

    def test_excel_sheet_name_syntax(self):
        self.write_cases("ui", ["A", "PASS", "logs/one.xlsx", "已读", ""])
        link = '<Relationship Id="r" Type="urn:test/worksheet" Target="worksheets/sheet1.xml"/>'
        for name in ["试" * 31, "Owner's data", "📅 周报", "试" * 32, "'开头", "结尾'",
                     "a/b", "a\\b", "a?b", "a*b", "a:b", "a[b", "a]b"]:
            with self.subTest(name=name):
                self.write_workbook(f'<sheet name="{name}" sheetId="1" r:id="r"/>', link)
                self.check(0 if name in ("试" * 31, "Owner's data", "📅 周报") else 1)

    def test_workbook_sheet_names_and_numbers_must_be_unambiguous(self):
        self.write_cases("ui", ["A", "PASS", "logs/one.xlsx", "已读", ""])
        first = '<sheet name="日程" sheetId="1" r:id="rId1"/>'
        links = ''.join(f'<Relationship Id="rId{i}" Type="urn:test/worksheet" '
                        f'Target="worksheets/sheet{i}.xml"/>' for i in (1, 2))
        for fields, code in [
            ('name="⠁⠀⠃" sheetId="02"', 0),
            ('name="日程表" sheetId="2"', 0),
            ('name="日程" sheetId="2"', 1),
            ('sheetId="2"', 1),
            ('name="  " sheetId="2"', 1),
            ('name="B" sheetId="1"', 1),
            ('name="B" sheetId="01"', 1),
            ('name="B" sheetId="+1"', 1),
            ('name="B"', 1),
            ('name="B" sheetId="0"', 1),
            ('name="B" sheetId="1.5"', 1),
        ]:
            with self.subTest(fields=fields):
                target = self.write_workbook(first + f'<sheet {fields} r:id="rId2"/>', links)
                with zipfile.ZipFile(target, "a") as archive:
                    archive.writestr("xl/worksheets/sheet2.xml", "<worksheet/>")
                self.check(code)

    def test_text_tail_and_invisible_results_are_not_evidence(self):
        tail = b"\xef\xbb\xbf" + b"row\n" * (checker.CHUNK // 2)
        self.file.with_name("tail.log").write_bytes(tail + b"\xff")
        self.file.with_name("nul.log").write_bytes(tail + b"partial\x00text")
        self.file.with_name("empty.txt").write_text("\u200e\u200f\u2061", encoding="utf8")
        self.write_cases("ui", ["A", "PASS", "logs/tail.log", "实测", ""],
                         ["B", "PASS", "logs/tail.log#L1", "实测", ""],
                         ["C", "PASS", "logs/nul.log", "实测", ""],
                         ["D", "PASS", "logs/empty.txt", "实测", ""],
                         ["E", "PASS", "logs/one.log", "\u200e", ""],
                         ["F", "PASS", "logs/one.log", "实测", ""])
        output = self.check(1)
        self.assertIn("证据路径有效 PASS 1", output)
        self.assertIn("排除 PASS 5", output)
        self.assertIn("缺少实际结果", output)

    def test_full_text_read_keeps_physical_line_count(self):
        self.file.write_bytes(b"A" * (checker.CHUNK - 1) + b"\r\n" + b"B" * checker.CHUNK + b"\r\n")
        self.write_cases("ui", ["A", "PASS", "logs/one.log#L1-L2", "实测", ""],
                         ["B", "PASS", "logs/one.log#L3", "实测", ""])
        output = self.check(1)
        self.assertIn("证据路径有效 PASS 1", output)
        self.assertIn("排除 PASS ui/B", output)

    @staticmethod
    def png(width, height, depth, color, interlace, compressed, palette=b""):
        def chunk(tag, data):
            return struct.pack(">I", len(data)) + tag + data + struct.pack(">I", zlib.crc32(tag + data))
        header = struct.pack(">IIBBBBB", width, height, depth, color, 0, 0, interlace)
        return (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", header)
                + (chunk(b"PLTE", palette) if palette else b"")
                + chunk(b"IDAT", compressed[:1]) + chunk(b"IDAT", compressed[1:])
                + chunk(b"IEND", b""))

    def test_indexed_png_checks_palette_after_unfiltering(self):
        # Two 8-bit indices in each row. First row [1, 1], second row
        # [1, 0] (valid) or [1, 2] (out of range), encoded for each filter.
        palette = b"\0\0\0\xff\xff\xff"
        for mode, first, good, bad in [(0, 1, 0, 2), (1, 1, 255, 1), (2, 0, 255, 1),
                                       (3, 1, 255, 1), (4, 0, 255, 1)]:
            for value in [good, bad]:
                with self.subTest(mode=mode, value=value):
                    data = zlib.compress(bytes([0, 1, 1, mode, first, value]))
                    blob = self.png(2, 2, 8, 3, 0, data, palette)
                    self.assertEqual(checker.valid_png(io.BytesIO(blob)), value == good)

    def test_indexed_png_packing_padding_and_interlaced_passes(self):
        palette = b"\0\0\0"
        for depth in (1, 2, 4):
            padding = (1 << (8 - depth)) - 1
            for value in (padding, padding + 1):
                with self.subTest(depth=depth, value=value):
                    blob = self.png(1, 1, depth, 3, 0, zlib.compress(bytes([0, value])), palette)
                    self.assertEqual(checker.valid_png(io.BytesIO(blob)), value == padding)
        # 3x2 Adam7 has passes of widths 1, 1, 1, 3. Previous rows must
        # never carry across passes, including the unused low bits.
        for last in (0x1f, 0x3f):
            raw = bytes([0, 0x7f, 2, 0x7f, 2, 0x7f, 2, last])
            data = self.png(3, 2, 1, 3, 1, zlib.compress(raw), palette)
            self.assertEqual(checker.valid_png(io.BytesIO(data)), last == 0x1f)

    def test_indexed_png_filter_state_survives_output_chunks(self):
        palette = b"\0\0\0\xff\xff\xff"
        w = checker.CHUNK + 9
        for last in (255, 1):
            raw = b"\x01\x01" + b"\0" * (w - 2) + bytes([last])
            raw += b"\x02" + b"\0" * w
            blob = self.png(w, 2, 8, 3, 0, zlib.compress(raw), palette)
            self.assertEqual(checker.valid_png(io.BytesIO(blob)), last == 255)

    def test_out_of_palette_screenshot_cannot_support_pass(self):
        self.write_cases("ui", ["A", "PASS", "logs/one.png", "截图", ""])
        target = self.file.with_suffix(".png")
        target.write_bytes(self.png(1, 1, 1, 3, 0, zlib.compress(b"\0\x80"), b"\0\0\0"))
        self.assertIn("排除 PASS ui/A", self.check(1))

    def test_png_deflate_and_scanline_integrity(self):
        raw = b"\0\x01"
        good = zlib.compress(raw)
        broken = [
            good[:-1], good[:-1] + bytes([good[-1] ^ 1]), good + good, good + b"tail",
            zlib.compress(b""), zlib.compress(raw[:1]), zlib.compress(raw + b"\0"),
            zlib.compress(b"\x05\x01"),
        ]
        rows = []
        for index, data in enumerate(broken):
            target = self.file.with_name(f"test{index}.png")
            target.write_bytes(self.png(1, 1, 8, 0, 0, data))
            rows.append([str(index), "PASS", "logs/" + target.name, "实测", ""])
        self.write_cases("ui", *rows)
        self.assertIn(f"排除 PASS {len(rows)}", self.check(1))

    def test_png_packed_pixels_alpha_adam7_and_bounded_output(self):
        # Adam7 passes for a 9 by 9 image. Each pass has its own filters and row padding.
        passes = [(2, 2), (1, 2), (3, 1), (2, 3), (5, 2), (4, 5), (9, 4)]
        rgba = b"".join((bytes([row % 5]) + b"\0" * (4 * width)) * height
                        for row, (width, height) in enumerate(passes))
        indexed = b"".join((b"\0" + b"\x00" * ((width + 7) // 8)) * height for width, height in passes)
        palette = b"\0\0\0\xff\xff\xff"
        long_row = b"\x03" + b"\0" * (checker.CHUNK + 3)
        valid = [
            (1, 1, 1, 0, 1, b"\0\x00", b""),
            (3, 2, 4, 0, 0, b"\0\x00\x00" * 2, b""),
            (2, 1, 16, 2, 0, b"\x01" + b"\0" * 12, b""),
            (2, 1, 16, 4, 0, b"\x04" + b"\0" * 8, b""),
            (9, 9, 8, 6, 1, rgba, b""),
            (9, 9, 1, 3, 1, indexed, palette),
            (len(long_row) - 1, 2, 8, 0, 0, long_row * 2, b""),
        ]
        for w, h, depth, color, interlace, pixels, colors in valid:
            with self.subTest(depth=depth, color=color):
                blob = self.png(w, h, depth, color, interlace, zlib.compress(pixels), colors)
                self.assertTrue(checker.valid_png(io.BytesIO(blob)))
        late_filter = long_row + b"\x05" + long_row[1:]
        bad = self.png(len(long_row) - 1, 2, 8, 0, 0, zlib.compress(late_filter))
        self.assertFalse(checker.valid_png(io.BytesIO(bad)))

    def test_format_controls_cannot_hide_header_aliases_or_quality_columns(self):
        table = self.write_cases("ui")
        header = ["功能编号", "验收状态", "证据位置", "实际结果", "缺陷编号"]
        for key in ["验收\u200e状态", "实际\u2067结果", "\u00ad证据位置", "一级\u200f模块",
                    "测\u200d试方式", "备\0注"]:
            with self.subTest(key=key):
                with table.open("w", encoding="utf8", newline="") as stream:
                    csv.writer(stream).writerows([header + [key], ["A", "PASS", "logs/one.log", "已读", "", "FAIL"]])
                self.check(1)

    def test_same_case_with_direction_marks_is_a_duplicate_in_results_and_roster(self):
        proof = ["PASS", "logs/one.log", "已读", ""]
        self.write_cases("ui", ["AB", *proof], ["A\u200eB", *proof])
        self.assertIn("排除 PASS 2", self.check(1))
        self.write_cases("ui", ["AB", *proof])
        roster = self.run_dir.parent / "expected.csv"
        roster.write_text("来源,功能编号\nui,AB\nui,A\u200eB\n", encoding="utf8")
        self.assertIn("预期清单第 3 行", self.check(1, "--expected-cases", str(roster)))
        roster.write_text("来源,功能编号\nui,A\u200eB\n", encoding="utf8")
        self.check(0, "--expected-cases", str(roster))

    def test_invisible_marks_do_not_create_keys_or_content(self):
        proof = ["PASS", "logs/one.log", "已读", ""]
        roster = self.run_dir.parent / "expected.csv"
        for mark in ("\u034f", "\ufe0f", "\U000e0100", "\u180b", "\u3164"):
            with self.subTest(mark=ascii(mark), field="id"):
                self.write_cases("ui", ["AB", *proof], ["A" + mark + "B", *proof])
                self.assertIn("排除 PASS 2", self.check(1))
            with self.subTest(mark=ascii(mark), field="roster"):
                self.write_cases("ui", ["AB", *proof])
                roster.write_text(f"来源,功能编号\nui,AB\nui,A{mark}B\n", encoding="utf8")
                self.assertIn("预期清单第 3 行", self.check(1, "--expected-cases", str(roster)))
            with self.subTest(mark=ascii(mark), field="header"):
                table = self.write_cases("ui")
                with table.open("w", encoding="utf8", newline="") as stream:
                    csv.writer(stream).writerows([
                        ["功能编号", "验收状态", "证据位置", "实际结果", "缺陷编号", f"验收{mark}状态"],
                        ["A", *proof, "FAIL"],
                    ])
                self.assertIn("表头", self.check(1))
            with self.subTest(mark=ascii(mark), field="content"):
                self.file.with_suffix(".csv").write_text(f",{mark}\n", encoding="utf8")
                self.file.with_suffix(".txt").write_text(mark, encoding="utf8")
                self.write_cases("ui", [mark, *proof], ["A", "PASS", "logs/one.csv", "实测", ""],
                                 ["B", "PASS", "logs/one.txt", "实测", ""],
                                 ["C", "PASS", "logs/one.log", mark, ""],
                                 ["D", "FAIL", "logs/one.log", "失败", mark])
                output = self.check(1)
                self.assertIn("排除 PASS 4", output)
                self.assertIn("证据路径有效 FAIL 0", output)

    def test_source_keys_preserve_exact_directory_names(self):
        proof = ["PASS", "logs/one.log", "已读", ""]
        self.write_cases("ui", ["A", *proof])
        roster = self.run_dir.parent / "expected.csv"
        args = ("--expected-cases", str(roster))
        for name in ("u\u200bi", "u\u202ei", "u\ufe0fi", "u\U000e0100i"):
            escaped = name.encode("unicode_escape").decode("ascii")
            with self.subTest(source=ascii(name), field="missing"):
                output = self.check(1, "--require-source", name)
                self.assertIn(f"{escaped}: 缺少 cases.csv", output)
                self.assertNotIn(name, output)
            self.write_cases(name, ["B", *proof])
            with self.subTest(source=ascii(name), field="mismatch"):
                roster.write_text(f"来源,功能编号\n{name},A\n", encoding="utf8")
                output = self.check(1, *args)
                self.assertIn(f"{escaped}/A: 缺少预期用例", output)
                self.assertNotIn(name, output)
            with self.subTest(source=ascii(name), field="valid"):
                roster.write_text(f"来源,功能编号\nui,A\n{name},B\n", encoding="utf8")
                self.check(0, *args, "--require-source", name)

    def test_multilingual_ids_paths_and_multiline_text_remain_valid(self):
        target = self.file.with_name("实\u200b测\ufe0f.log")
        target.write_text("दस्तावेज़\n实测", encoding="utf8")
        proof = ["PASS", f"logs/{target.name}#L2\nlogs/one.log", "第一行\n第二行 👩‍💻", ""]
        self.write_cases("测试", ["e", *proof], ["e\u0301", *proof], ["क", *proof], ["कि", *proof])
        roster = self.run_dir.parent / "expected.csv"
        roster.write_text("来源,功能编号\n测试,e\n测试,e\u0301\n测试,क\n测试,कि\n", encoding="utf8")
        self.assertIn("证据路径有效 PASS 4", self.check(0, "--expected-cases", str(roster)))
        target.unlink()
        self.assertIn("排除 PASS 测试/e\u0301", self.check(1))

    def test_control_characters_in_keys_cannot_inject_diagnostics(self):
        roster = self.run_dir.parent / "expected.csv"
        args = ("--expected-cases", str(roster))
        proof = ["PASS", "logs/one.log", "已读", ""]
        marker = "SYNTHETIC_ROW_17"
        for control in ("\r\n", "\x1b", "\x85", "\u2028", "\u2029", "\t"):
            invalid = "A" + control + marker
            with self.subTest(control=ascii(control), field="result"):
                self.write_cases("ui", [invalid, *proof])
                roster.write_text("来源,功能编号\nui,A\n", encoding="utf8")
                output = self.check(1, *args)
                self.assertIn("缺少预期用例", output)
                self.assertIn("排除 PASS ui/?", output)
                self.assertIn("控制字符", output)
                self.assertNotIn(marker, output)
            self.write_cases("ui", ["A", *proof])
            for row in (["ui", invalid], [invalid, "A"]):
                with self.subTest(control=ascii(control), row=ascii(row)):
                    with roster.open("w", encoding="utf8", newline="") as stream:
                        csv.writer(stream).writerows([["来源", "功能编号"], row])
                    output = self.check(1, *args)
                    self.assertIn("预期清单第", output)
                    self.assertIn("控制字符", output)
                    self.assertNotIn(marker, output)
            with self.subTest(control=ascii(control), field="cli"):
                output = self.check(1, "--require-source", invalid)
                self.assertIn("控制字符", output)
                self.assertNotIn(marker, output)

    def test_control_characters_in_headers_and_directory_names(self):
        marker = "SYNTHETIC_LABEL_17"
        table = self.write_cases("ui")
        with table.open("w", encoding="utf8", newline="") as stream:
            csv.writer(stream).writerows([
                ["功能编号", "验收状态", "证据位置", "实际结果", "缺陷编号", "备\n注"],
                ["A", "PASS", "logs/one.log", "已读", "", "样本"],
            ])
        self.write_cases("x\u2028" + marker, ["A", "PASS", "logs/one.log", "已读", ""])
        output = self.check(1)
        self.assertIn("表头", output)
        self.assertIn("来源", output)
        self.assertIn("证据路径有效 PASS 0", output)
        self.assertNotIn(marker, output)

    def test_source_arguments_cannot_echo_accidental_paths(self):
        self.write_cases("ui", ["A", "PASS", "logs/one.log", "已读", ""])
        marker = "SYNTHETIC_DIRECTORY_17"
        roster = self.run_dir.parent / "expected.csv"
        for path in (f"C:\\{marker}\\ui", f"/{marker}/ui", f"../{marker}"):
            roster.write_text(f"来源,功能编号\n{path},A\n", encoding="utf8")
            for args in (("--require-source", path), ("--expected-cases", str(roster))):
                with self.subTest(source=path, option=args[0]):
                    output = self.check(1, *args)
                    self.assertNotIn(marker, output)
                    self.assertIn("来源", output)

    def test_input_errors_do_not_echo_paths(self):
        self.write_cases("ui", ["A", "PASS", "logs/one.log", "已读", ""])
        marker = "SYNTHETIC_PATH_17"
        missing = self.run_dir.parent / (marker + ".csv")
        with self.subTest(file="roster"):
            output = self.check(1, "--expected-cases", str(missing))
            self.assertIn("验收校验失败", output)
            self.assertNotIn(marker, output)
        stdout, stderr = io.StringIO(), io.StringIO()
        with mock.patch.object(checker, "read_cases", side_effect=OSError(f"problem\n{marker}")):
            with redirect_stdout(stdout), redirect_stderr(stderr):
                self.assertEqual(checker.check(self.run_dir, []), 1)
        self.assertIn("ui:", stderr.getvalue())
        self.assertNotIn(marker, stderr.getvalue())

    def test_nul_does_not_repair_status_or_cover_missing_cases(self):
        roster = self.run_dir.parent / "expected.csv"
        roster.write_text("来源,功能编号\nui,AB\n", encoding="utf8")
        args = ("--expected-cases", str(roster))
        self.write_cases("ui", ["A\0B", "PASS", "logs/one.log", "已读", ""],
                         ["C", "PA\0SS", "logs/one.log", "已读", ""],
                         ["D", "PASS", "logs/one.log", "x\0y", ""])
        output = self.check(1, *args)
        self.assertIn("缺少预期用例", output)
        self.assertIn("证据路径有效 PASS 0", output)
        self.assertNotIn("\0", output)
        self.write_cases("ui", ["AB", "PASS", "logs/one.log", "已读", ""])
        roster.write_text("来源,功能编号\nui,A\0B\n", encoding="utf8")
        self.assertIn("预期清单第 2 行", self.check(1, *args))

    def test_roster_link_outside_the_batch_is_not_an_independent_file(self):
        self.write_cases("ui", ["A", "PASS", "logs/one.log", "已读", ""])
        roster = self.run_dir.parent / "expected.csv"
        roster.write_text("来源,功能编号\nui,A\n", encoding="utf8")
        alias = roster.with_name("alias.csv")
        try:
            alias.symlink_to(roster)
        except OSError:
            self.skipTest("test host does not permit symbolic links")
        self.check(0, "--expected-cases", str(roster))
        self.check(1, "--expected-cases", str(alias))

    def test_windows_alias_does_not_bypass_format_validation(self):
        self.file.with_name("wrong.png").write_bytes(b"not an image")
        self.file.with_name("wrong.json").write_bytes(b"{")
        self.write_cases("ui", ["A", "PASS", "logs/wrong.png.", "已读", ""],
                         ["B", "PASS", "logs/wrong.json..", "已读", ""],
                         ["C", "PASS", "logs/one.log", "已读", ""])
        output = self.check(1)
        self.assertIn("排除 PASS 2", output)
        self.assertIn("证据路径有效 PASS 1", output)

    def test_glob_escape_selects_literal_brackets_only(self):
        self.file.with_name("sample1.log").write_bytes(b"ok")
        target = self.file.with_name("sample[1].log")
        target.write_bytes(b"")
        self.write_cases("ui", ["A", "PASS", "logs/sample[[]1].log", "已读", ""],
                         ["B", "PASS", "logs/sample[1].log", "已读", ""])
        self.assertIn("排除 PASS ui/A", self.check(1))
        target.write_bytes(b"literal")
        self.check(0)


    def test_batch_directory_cannot_be_a_link(self):
        self.write_cases("ui", ["A", "PASS", "logs/one.log", "已读", ""])
        self.check(0)
        alias = self.run_dir.parent / "alias"
        try:
            alias.symlink_to(self.run_dir, target_is_directory=True)
        except OSError:
            self.skipTest("test host does not permit symbolic links")
        self.run_dir = alias
        self.assertIn("链接", self.check(1))

    def assert_changed(self, hook, operation, roster=None, *, when=None):
        original = getattr(checker, hook)
        applied = False

        def mutate(*args, **kwargs):
            nonlocal applied
            if not applied and (when is None or when(*args)):
                applied = True
                operation()
            return original(*args, **kwargs)

        stdout, stderr = io.StringIO(), io.StringIO()
        args = ["check_acceptance.py", str(self.run_dir)]
        if roster is not None:
            args.extend(["--expected-cases", str(roster)])
        with mock.patch.object(checker, hook, mutate), redirect_stdout(stdout), redirect_stderr(stderr):
            with mock.patch.object(sys, "argv", args):
                code = checker.main()
        self.assertTrue(applied)
        self.assertEqual(code, 1)
        self.assertNotIn("证据路径有效", stdout.getvalue())
        self.assertIn("变化", stderr.getvalue())

    def test_source_case_change_cannot_satisfy_the_old_roster(self):
        table = self.write_cases("ui", ["A", "PASS", "logs/one.log", "已读", ""])
        roster = self.run_dir.parent / "expected.csv"
        roster.write_text("来源,功能编号\nui,A\n", encoding="utf8")
        self.assert_changed("valid_content", lambda: table.parent.rename(table.parent.with_name("UI")), roster)
        self.assertIn("ui: 缺少 cases.csv", self.check(1, "--expected-cases", str(roster)))

    def test_manifest_replaced_after_discovery_cannot_prove_itself(self):
        table = self.write_cases("ui", ["A", "PASS", "evidence/ui/cases.csv", "已读", ""])
        replacement = table.with_name("copy.csv")
        replacement.write_bytes(table.read_bytes())
        self.assertIn("排除 PASS ui/A", self.check(1))
        self.assert_changed("read_cases", lambda: replacement.replace(table))
        self.assertIn("排除 PASS ui/A", self.check(1))

    def test_evidence_replaced_after_stat_cannot_become_a_manifest_link(self):
        table = self.write_cases("ui", ["A", "PASS", "logs/one.log", "已读", ""])
        replacement = self.file.with_name("replacement.log")
        try:
            os.link(table, replacement)
        except OSError:
            self.skipTest("test volume does not support hard links")
        self.assert_changed("fingerprint", lambda: replacement.replace(self.file), when=lambda p: p == self.file)
        self.assertIn("排除 PASS ui/A", self.check(1))

    def test_missing_literal_file_restored_before_final_check(self):
        self.write_cases("ui", ["A", "PASS", "logs/missing.log;logs/one.log", "已读", ""])
        target = self.file.with_name("missing.log")
        self.assert_changed("valid_content", lambda: target.write_bytes(b"new evidence"))
        self.assertIn("证据路径有效 PASS 1", self.check(0))

    def test_batch_parent_alias_retargeted_during_check(self):
        self.write_cases("ui", ["A", "PASS", "logs/one.log", "已读", ""])
        root = self.run_dir.parent
        first, second, alias = root / "first", root / "second", root / "alias"
        first.mkdir()
        second.mkdir()
        self.run_dir.rename(first / "run")
        try:
            alias.symlink_to(first, target_is_directory=True)
        except OSError:
            self.skipTest("test host does not permit symbolic links")
        self.run_dir = alias / "run"

        def change():
            alias.unlink()
            alias.symlink_to(second, target_is_directory=True)

        self.assert_changed("valid_content", change)

    def test_external_roster_parent_retargeted_to_a_hard_link(self):
        self.write_cases("ui", ["A", "PASS", "logs/one.log", "已读", ""])
        root = self.run_dir.parent
        first, second, alias = root / "first", root / "second", root / "alias"
        first.mkdir()
        second.mkdir()
        roster = first / "expected.csv"
        roster.write_text("来源,功能编号\nui,A\n", encoding="utf8")
        try:
            os.link(roster, second / roster.name)
            alias.symlink_to(first, target_is_directory=True)
        except OSError:
            self.skipTest("test host does not permit links")

        def change():
            alias.unlink()
            alias.symlink_to(second, target_is_directory=True)

        self.assert_changed("valid_content", change, alias / roster.name)

    def test_earlier_inputs_changed_during_final_fingerprints(self):
        roster = self.run_dir.parent / "expected.csv"
        other = self.file.with_name("two.log")
        table = self.write_cases("ui", ["A", "PASS", "logs/one.log;logs/two.log", "已读", ""])
        for label, target in (("proof", self.file), ("manifest", table), ("roster", roster)):
            with self.subTest(label=label):
                self.write_cases("ui", ["A", "PASS", "logs/one.log;logs/two.log", "已读", ""])
                self.file.write_bytes(b"fixture")
                other.write_bytes(b"other")
                roster.write_text("来源,功能编号\nui,A\n", encoding="utf8")
                seen = 0

                def second_read(path):
                    nonlocal seen
                    if path == other:
                        seen += 1
                    return seen == 2

                self.assert_changed("fingerprint", lambda: target.write_bytes(b""), roster, when=second_read)

    def test_inputs_change_after_a_successful_read(self):
        roster = self.run_dir.parent / "expected.csv"
        other = self.file.with_name("two.log")
        source = self.run_dir / "evidence" / "api" / "cases.csv"
        source.parent.mkdir(parents=True)
        row = ["A", "PASS", "logs/one.log;logs/t*.log", "已读取", ""]
        table = self.write_cases("ui", row)
        original = checker.valid_content

        def rewrite(path, old, new):
            info = path.stat()
            data = path.read_bytes()
            self.assertIn(old, data)
            path.write_bytes(data.replace(old, new))
            os.utime(path, ns=(info.st_atime_ns, info.st_mtime_ns))

        for kind, change in [
            ("delete", self.file.unlink),
            ("proof", lambda: rewrite(self.file, b"fixture", b"       ")),
            ("manifest", lambda: rewrite(table, b"PASS", b"FAIL")),
            ("roster", lambda: rewrite(roster, b"ui,A", b"ui,B")),
            ("glob", lambda: self.file.with_name("three.log").write_bytes(b"")),
            ("source", lambda: source.write_bytes(b"")),
        ]:
            with self.subTest(kind=kind):
                self.write_cases("ui", row)
                roster.write_text("来源,功能编号\nui,A\n", encoding="utf8")
                self.file.write_bytes(b"fixture")
                other.write_bytes(b"also valid")
                source.unlink(missing_ok=True)
                self.file.with_name("three.log").unlink(missing_ok=True)

                def mutate(path, *args):
                    result = original(path, *args)
                    if path == other:
                        change()
                    return result

                stdout, stderr = io.StringIO(), io.StringIO()
                with mock.patch.object(checker, "valid_content", mutate), redirect_stdout(stdout), redirect_stderr(stderr):
                    code = checker.check(self.run_dir.resolve(), [], roster)
                self.assertEqual(code, 1)
                self.assertNotIn("证据路径有效 PASS", stdout.getvalue())
                self.assertIn("变化", stderr.getvalue())
                self.assertNotIn("three.log", stderr.getvalue())


if __name__ == "__main__":
    unittest.main()
