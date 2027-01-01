import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import backout
import check


class HistoryTests(unittest.TestCase):
    def test_documented_coverage_uses_the_same_denominators_as_ci(self):
        upstream = check.ledger(check.LEDGER.read_text("utf8"))
        branch = check.ledger(check.BRANCH.read_text("utf8"))
        expected = list(check.coverage_rows(upstream, branch))
        doc = (check.ROOT / "ci/README.md").read_text("utf8")
        # Ignore alignment spaces, but show all corrected rows if the audit changes.
        rows = {"".join(line.split()) for line in doc.splitlines() if line.startswith("|")}
        self.assertTrue(all("".join(row.split()) in rows for row in expected),
                        "Update the audit table in ci/README.md:\n" + "\n".join(expected))

    def test_ledger_does_not_silently_shrink(self):
        record = "1234567\tcase\tgo\tpkg/notify\tTestSend"
        cases = check.ledger(record)
        with self.assertRaises(ValueError):
            check.ledger(record + "\n" + record)
        for bad in ("gap", "backout", "static"):
            gate = "vet" if bad == "static" else "-"
            weaker = check.ledger(f"1234567\tcase\t{bad}\t{gate}\t-")
            with self.assertRaisesRegex(ValueError, "lost existing"):
                check.compare(cases, weaker)
        with self.assertRaises(ValueError):
            check.compare(cases, {})
        with self.assertRaises(ValueError):
            check.ledger("1234567\tcase\tduplicate\t7654321\t-")
        with self.assertRaises(ValueError):
            check.compare({"abcdef0": ("gap", "-", "-")}, {"abcdef0": ("other", "-", "-")})
        with self.assertRaisesRegex(ValueError, "lost existing"):
            check.compare({"abcdef0": ("static", "cgo", "-")}, {"abcdef0": ("static", "vet", "-")})
        with self.assertRaisesRegex(ValueError, "lost existing"):
            check.compare({"abcdef0": ("backout", "-", "-")}, {"abcdef0": ("gap", "-", "-")})
        check.compare({"1234567": ("backout", "-", "-")}, cases)

    def test_subtest_cannot_be_replaced_by_its_parent(self):
        def scope(name):
            return {"1234567": ("go", "pkg/notify", name)}

        child = scope("TestSend/context/canceled")
        for parent in ("TestSend", "TestSend/context"):
            with self.assertRaisesRegex(ValueError, "lost existing"):
                check.compare(child, scope(parent))
            check.compare(scope(parent), child)
        check.compare(child, scope("TestCanceledSend"))

    def test_coverage_counts_records_without_rounding_up(self):
        cases = {i: ("static", "vet", "-") for i in range(8)}
        cases.update(old=("backout", "-", "-"), unknown=("unclear", "-", "-"),
                     missing=("gap", "-", "-"), duplicate=("duplicate", "old", "-"))
        self.assertEqual(check.coverage(cases, 90), (8, 9, 10))
        cases["new"] = ("gap", "-", "-")
        with self.assertRaises(ValueError):
            check.coverage(cases, 90)

    def test_repairs_use_the_exact_98_percent_threshold(self):
        cases = {i: ("go", "pkg/notify", f"TestSend{i}") for i in range(48)}
        cases["gap"] = ("gap", "-", "-")
        # 48/49 rounds to 98% when shown with no decimal places.
        with self.assertRaisesRegex(ValueError, "48/49, minimum 98%"):
            check.coverage(cases)
        cases["old"] = ("backout", "-", "-")
        self.assertEqual(check.coverage(cases), (48, 49, 50))
        with self.assertRaisesRegex(ValueError, "0/0"):
            check.coverage({"empty": ("other", "-", "-")})

    def test_branch_classifications_are_complete_distinct_and_disjoint(self):
        go = ("go", "pkg/notify", "TestSend")
        fixes = {"abcdef0": go}
        branch = {"1111111": go, "2222222": ("other", "-", "-")}
        ids = ["1" * 40, "2" * 40]
        with patch.object(backout, "git", return_value="\n".join(ids).encode()) as git:
            check.branch_records(fixes, branch, [check.BRANCH_TIP])
            git.assert_called_once_with(check.ROOT, "rev-list", backout.BASELINE + ".." + check.BRANCH_TIP)
            extended = {**branch, "3333333": go}
            check.branch_records(fixes, extended, [check.BRANCH_TIP, "3" * 40], branch)
            with self.assertRaisesRegex(ValueError, "one new local commit"):
                check.branch_records(fixes, extended, [check.BRANCH_TIP, "3" * 40, "3" * 39 + "4"], branch)
            for bad in ({"1111111": go}, {**branch, "3333333": go}, {**branch, "11111111": go},
                        {**branch, "abcdef0": go}, {**branch, "abcdef01": go}, {**branch, "#1": go},
                        {**branch, "1111111": ("backout", "-", "-")}):
                with self.subTest(bad=bad), self.assertRaises(ValueError):
                    check.branch_records(fixes, bad, [check.BRANCH_TIP])
            git.return_value = (ids[0] + "\n" + "1" * 39 + "2").encode()
            with self.assertRaisesRegex(ValueError, "one local classification"):
                check.branch_records(fixes, branch, [check.BRANCH_TIP])
            git.reset_mock()
            check.branch_records(fixes, branch, ["squashed"])
            check.branch_records(fixes, extended, ["3" * 40], branch)
            with self.assertRaisesRegex(ValueError, "one new local commit"):
                check.branch_records(fixes, extended, ["squashed"], branch)
            git.assert_not_called()

    def test_history_uses_the_whole_change_base_even_with_an_external_mirror(self):
        old = "1234567\tcase\tgo\tpkg/notify\tTestSend"
        weaker = check.ledger("1234567\tcase\tgap\t-\t-")
        mirror = Path("mirror")
        base = "a" * 40
        for path in ("ci/history.tsv", "ci/branch.tsv"):
            calls = []

            def git(repo, *args):
                calls.append((repo, *args))
                if args[0] == "rev-parse":
                    return b"false\n"
                if args[0] == "ls-tree":
                    return b"blob" if args[-1] == path else b""
                if args[0] == "show":
                    return old.encode()
                self.fail(f"unexpected Git command {args}")

            with patch.object(backout, "git", side_effect=git):
                with self.assertRaisesRegex(ValueError, "lost existing"):
                    check.history(weaker, weaker, mirror, base)
                self.assertIn((check.ROOT, "show", base + ":" + path), calls)
                self.assertNotIn((mirror, "show", base + ":" + path), calls)
                with self.assertRaisesRegex(ValueError, "full base commit SHA"):
                    check.history(weaker, weaker, mirror, "--help")

    def test_candidate_review_uses_ids_not_untrusted_subjects(self):
        rows = [("3d394a9", "DEBUG"), ("1234567", "FIX: title"), ("2345678", "修复：标题"),
                ("3456789", "Regression"), ("4567890", "feature"),
                ("5678901", "feature\n\n避免队列死锁\n::error::do not echo")]
        log = "".join(f"{key.ljust(40, '0')}\0{body}\0" for key, body in rows)
        with patch.object(backout, "git", return_value=log.encode()):
            self.assertEqual(list(check.unreviewed(".", "HEAD", {"1234567": None})),
                             [key.ljust(40, "0") for key in ["2345678", "3456789", "5678901"]])
        with patch.object(backout, "git", return_value=b""):
            self.assertEqual(list(check.unreviewed(".", "HEAD", {})), [])

    def test_every_upstream_commit_has_one_review_decision(self):
        ids = ["a" * 40, "b" * 40, "c" * 40]
        records = {"aaaaaaa": ("backout", "-", "-"), "#1": ("gap", "-", "-")}
        with patch.object(backout, "git", return_value="\n".join(ids).encode()):
            self.assertEqual(list(check.revisions(".", records, "feature\tbbbbbbb ccccccc")), [ids[0]])
            for reviewed in ("", "feature\tbbbbbbb", "feature\tbbbbbbb bbbbbbbb ccccccc",
                             "feature\taaaaaaaa bbbbbbb ccccccc", "feature\tbbbbbbb ccccccc ddddddd",
                             " \tbbbbbbb ccccccc", "feature\tb ccccccc"):
                with self.subTest(reviewed=reviewed), self.assertRaises(ValueError):
                    list(check.revisions(".", records, reviewed))

    def test_restored_block_in_moved_file(self):
        before = """func canRead(ctx context.Context, session *Session) bool {
            if session.Expired(ctx) { return false }
            return session.Active()
        }"""
        after = before.replace("session.Active()", "session.Active() && session.Allowed(ctx)")
        blocks = set(backout.old_blocks(before, after, [(b"1", b"4")]))
        self.assertEqual(len(blocks), 1)
        rules = [("abcdef0", blocks)]
        self.assertEqual(list(backout.restored(rules, [("fixed.go", after)])), [])
        moved = before.replace("if session", "/* note */ if\nsession").replace("()", "( )")
        self.assertEqual(list(backout.restored(rules, [("other/new.go", moved)])),
                         [("abcdef0", ["other/new.go"])])
        self.assertFalse(list(backout.old_blocks(before, moved, [(b"1", b"4")])))
        self.assertNotEqual(backout.tokens('f("1 2")'), backout.tokens('f("12")'))

    def test_mixed_commit_uses_only_the_historical_source_of_the_defect(self):
        revision = "1" * 40
        def patch_for(path):
            return (f"diff --git a/{path} b/{path}\nindex {'a'*40}..{'b'*40} 100644\n"
                    "@@ -4,5 +4,8 @@\n")
        diff = ("commit " + revision + "\n" + patch_for("page.go") + patch_for("logic.go")).encode()
        with patch.object(backout, "git", return_value=diff), \
                patch.dict(backout.HISTORICAL_FILES, {revision[:7]: ("logic.go",)}):
            self.assertEqual(list(backout.changes(".", [revision], 0)),
                             [(revision, "a"*40, "b"*40, [(b"4", b"5")])])
        # A move can also drop all surrounding context. A substantial
        # deleted statement must remain recognizable in its new location.
        shared = "func run() {\n"
        deleted = "if session.Active() && session.Role() == role { return user.Read(input, true) }\n"
        blocks = set(backout.old_blocks(shared + deleted + "}", shared + "}", [(b"2", b"1")]))
        self.assertEqual(len(blocks), 1)
        self.assertEqual(list(backout.restored([(revision, blocks)], [("moved.go", deleted)])),
                         [(revision, ["moved.go"])])

    def test_consistent_local_renames_preserve_calls_fields_and_literals(self):
        src = """func visible(ctx context.Context, repo *Store) bool {
            record, err := repo.Load(ctx, "scope")
            if err != nil { return false }
            return record.Active && record.owner == repo.owner && record.Check(ctx)
        }"""
        pattern = backout.LocalNames.pattern(backout.tokens(src))
        self.assertIsNotNone(pattern)
        rules = [("abc1234", {pattern})]
        moved = src.replace("record", "item").replace("err", "failure")
        self.assertEqual(list(backout.restored(rules, [("moved.go", "package p\n/* moved */ " + moved)])),
                         [("abc1234", ["moved.go"])])
        for change in (
            ("item.Check", "other.Check"), ("failure", "item"), ("item", "repo"),
            ("item", "true"), ("Load", "Get"), ("Active", "Admin"),
            ("owner", "tenant"), ('"scope"', '"other"'), ("!=", "=="), ("ctx", "other"),
        ):
            with self.subTest(change=change):
                self.assertFalse(list(backout.restored(rules, [("different.go", moved.replace(*change))])))
        self.assertIsNone(backout.LocalNames.pattern(backout.tokens("x := f(); return x")))
        self.assertIsNone(backout.LocalNames.pattern(backout.tokens(src.replace(":=", "="))))

    def test_actual_git_controls_and_current_checkout(self):
        with tempfile.TemporaryDirectory() as temp:
            repo = Path(temp)
            backout.git(repo, "init", "-q")

            def commit():
                backout.git(repo, "add", "--", ".")
                backout.git(repo, "-c", "user.name=fixture", "-c", "user.email=test@example.invalid",
                            "-c", "core.hooksPath=.disabled", "commit", "-q", "--no-gpg-sign", "-m", "fixture")
                return backout.git(repo, "rev-parse", "HEAD").decode().strip()

            before = """package example
func visible(session *Session, role string) bool {
    if session.IsExpired() { return false }
    current, err := session.Lookup(role)
    if err != nil { return false }
    return current.Active() && role != ""
}
"""
            after = before.replace('role != ""', 'role == "admin"')
            source = repo / "roles.go"
            source.write_text(before, encoding="utf8")
            commit()
            source.write_text(after, encoding="utf8")
            repair = commit()
            cases = {repair[:7]: ("backout", "-", "-")}
            with patch.object(backout, "ROOT", repo), patch.object(backout, "BASELINE", repair):
                self.assertEqual(list(check.revisions(repo, cases)), [repair])
                backout.check(repo, [repair])
                (repo / "fixture_test.go").write_text(before, encoding="utf8")
                backout.check(repo, [repair])
                (repo / "renamed.go").write_text(before.replace("current", "selected"), encoding="utf8")
                with self.assertRaisesRegex(ValueError, "renamed.go"):
                    backout.check(repo, [repair])
                # A pre-existing renamed copy only disqualifies the looser
                # pattern. Restoring the exact old block must still fail.
                with patch.object(backout, "BASELINE", commit()):
                    backout.check(repo, [repair])
                    (repo / "exact.go").write_text(before, encoding="utf8")
                    with self.assertRaisesRegex(ValueError, "exact.go"):
                        backout.check(repo, [repair])
                (repo / "moved.go").write_text(before.replace("&&", "&& /* note */"), encoding="utf8")
                with self.assertRaisesRegex(ValueError, "moved.go"):
                    backout.check(repo, [repair])
                # When the initial audit still contains this block outside the
                # fix, the entire rule has no unambiguous evidence.
                with patch.object(backout, "BASELINE", commit()):
                    with self.assertRaisesRegex(ValueError, "missing historical controls"):
                        backout.check(repo, [repair])

    def test_relocation_controls_cannot_be_satisfied_by_the_stricter_matcher(self):
        block = backout.tokens("""value, err := storage.Load(key, "record")
            if err != nil { return nil, err }
            if value.Active && value.Owner == user.ID { return value, nil }""")
        relaxed = backout.LocalNames.pattern(block)
        self.assertIsNotNone(relaxed)
        commit = "a" * 40
        rules = [(commit, {block, relaxed})]
        cases = {"aaaaaaa": ("backout", "-", "-")}
        check.verify_rename_controls(cases, backout.check_moved_blocks(rules))
        with patch.object(relaxed, "matches", return_value=False):
            with self.assertRaisesRegex(ValueError, "moved-block control"):
                backout.check_moved_blocks(rules)
        with self.assertRaisesRegex(ValueError, "rename coverage"):
            check.verify_rename_controls(cases, backout.check_moved_blocks([(commit, {block})]))
        with patch.object(check, "EXACT_ONLY", {"aaaaaaa"}):
            check.verify_rename_controls(cases, set())
            with self.assertRaisesRegex(ValueError, "exact-only"):
                check.verify_rename_controls(cases, {commit})

    def test_source_selection_survives_script_and_component_extension_changes(self):
        with tempfile.TemporaryDirectory() as temp:
            repo = Path(temp)
            backout.git(repo, "init", "-q")
            sources = {"deploy.cmd", "tasks.cjs", "view.jsx", "form.tsx"}
            for name in sources | {"view.spec.jsx", "form.test.tsx", "mock_test.go"}:
                (repo / name).write_text("fixture " + name, encoding="utf8")
            with patch.object(backout, "ROOT", repo):
                self.assertEqual(set(dict(backout.current_sources())), sources)
            backout.git(repo, "add", "--", ".")
            tree = backout.git(repo, "write-tree").decode().strip()
            self.assertEqual(backout.tree(repo, tree), {
                backout.git(repo, "hash-object", name).decode().strip() for name in sources
            })

    def test_mixed_file_keeps_only_hunk_covering_reviewed_parent_position(self):
        revision = "2" * 40
        diff = (f"commit {revision}\ndiff --git a/page.go b/page.go\nindex {'a'*40}..{'b'*40} 100644\n"
                "@@ -1,7 +1,4 @@\n@@ -8 +5 @@\n@@ -27,8 +25,7 @@\n@@ -42,0 +39,3 @@\n").encode()
        with patch.object(backout, "git", return_value=diff):
            for point, expected in ((8, (b"8", b"")), (34, (b"27", b"8")), (42, (b"42", b"0"))):
                with patch.dict(backout.PARENT_HUNKS, {revision[:7]: point}):
                    self.assertEqual(list(backout.changes(".", [revision], 3)),
                                     [(revision, "a"*40, "b"*40, [expected])])
            with patch.dict(backout.PARENT_HUNKS, {revision[:7]: 35}):
                self.assertEqual(list(backout.changes(".", [revision], 3)), [])

    def test_readme_table_width(self):
        table = "a | b\n:---|---:\n"
        check.check_tables(table + "| x\\|y | z |\n| x |\n")
        check.check_tables("~~~\n" + table + "a|b|c\n~~~")
        with self.assertRaises(ValueError):
            check.check_tables(table + "a|b|c")


class ReportTests(unittest.TestCase):
    def test_race_runs_require_each_scenario_in_the_expected_package(self):
        self.assertEqual(set(check.RACE_CASES), {"race-core", "race-api", "race-worker"})
        for group, packages in check.RACE_CASES.items():
            results = [(pkg, name) for pkg, tests in packages.items() for name in tests.split()]
            check.verify_race(group, [*results, ("extra", "TestNewCase")])
            with self.assertRaisesRegex(ValueError, "missing " + group):
                check.verify_race(group, [])
            for item in results:
                other = [entry for entry in results if entry != item]
                for substitute in [("other", item[1]), (item[0], item[1] + "/child")]:
                    with self.subTest(group=group, item=item, substitute=substitute):
                        with self.assertRaisesRegex(ValueError, "missing " + group):
                            check.verify_race(group, [*other, substitute])

    def test_historical_go_requires_each_control_in_its_own_package(self):
        cases = check.ledger(check.LEDGER.read_text("utf8"))
        events = [(pkg, suite + "/" + sha) for (pkg, suite), ids in check.GO_CONTROLS.items()
                  for sha in ids.split()]
        check.verify_go_controls(cases, events)
        for missing in ([], events[:-1], [*events[:-1], ("unrelated", events[-1][1])],
                        [*events[:-1], ("tools/guardrails", "TestHistoricalLifecycle")]):
            with self.assertRaisesRegex(ValueError, "missing historical Go controls"):
                check.verify_go_controls(cases, missing)
        with self.assertRaisesRegex(ValueError, "missing from upstream ledger"):
            check.verify_go_controls({}, events)

    def test_go_requires_execution_and_package_success(self):
        def events(*actions):
            for action in actions:
                row = {"Package": "cscan/pkg/notify", "Action": action}
                if action == "done":
                    row["Action"] = "pass"
                else:
                    row["Test"] = "TestSend"
                yield json.dumps(row)

        for actions in [("run", "skip"), ("run", "pass"), ("run", "done"), ("run", "fail")]:
            with self.assertRaises(ValueError):
                check.go_events(events(*actions))
        cases = check.ledger("1234567\tcase\tgo\tpkg/notify\tTestSend")
        results = check.go_events(events("run", "pass", "done"))
        with self.assertRaisesRegex(ValueError, "privacy"):
            check.verify(cases, "go", results)
        lint = [("ci/privacy", "TestAPIPrivacy")]
        check.verify(cases, "go", results + lint)
        for missing in [[], [("other", "TestSend")], [("pkg/notify", "TestSendOther")]]:
            with self.assertRaises(ValueError):
                check.verify(cases, "go", missing + lint)

    def test_subtests_require_the_named_case_and_a_running_top_level_test(self):
        def event(action, name=None):
            return json.dumps({"Action": action, "Test": name, "Package": "cscan/pkg/notify"})

        parent, child = "TestSend", "TestSend//api/v1"
        events = [event("run", parent), event("run", child), event("pass", child),
                  event("pass", parent), event("pass")]
        cases = {"1234567": ("go", "pkg/notify", child)}
        lint = [("ci/privacy", "TestAPIPrivacy")]
        check.verify(cases, "go", check.go_events(events) + lint)
        with self.assertRaisesRegex(ValueError, "without running parent"):
            check.go_events([events[1], events[2], events[4]])
        with self.assertRaisesRegex(ValueError, "pass without run"):
            check.go_events([events[0], *events[2:]])
        with self.assertRaisesRegex(ValueError, "expected one passing"):
            check.verify(cases, "go", check.go_events([events[0], *events[3:]]) + lint)

    def test_vitest_requires_unambiguous_pass(self):
        case = dict(status="passed", title="reads", fullName="profile reads", failureMessages=[])
        suite = dict(name="Profile.test.js", status="passed", assertionResults=[case])
        report = dict(success=True, testResults=[suite], numTotalTests=1, numPassedTests=1)
        results = check.vitest(report)
        cases = check.ledger("1234567\tcase\tweb\tProfile\treads")
        check.verify(cases, "web", results)
        with self.assertRaises(ValueError):
            check.verify(cases, "web", results * 2)
        case["status"] = "pending"
        with self.assertRaises(ValueError):
            check.vitest(report)

    def test_browser_rejects_flaky_and_unexpected_results(self):
        attempt = dict(status="passed", retry=0, errors=[])
        test = dict(status="expected", expectedStatus="passed", results=[attempt])
        spec = dict(file="page.spec.js", title="visible", ok=True, tests=[test])
        report = dict(suites=[dict(specs=[spec])], errors=[], stats=dict(expected=1))
        self.assertEqual(check.playwright(report), [("page", "visible")])
        for key, value in (("retry", 1), ("status", "skipped"), ("errors", ["failed"])):
            test["results"] = [{**attempt, key: value}]
            with self.assertRaises(ValueError):
                check.playwright(report)
