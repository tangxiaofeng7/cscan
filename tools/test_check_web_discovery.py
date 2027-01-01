import io
import unittest
from contextlib import redirect_stdout
from copy import deepcopy
from pathlib import Path

if __package__:
    from .check_web_discovery import verify_discovery
else:
    from check_web_discovery import verify_discovery


FILE = "web/src/tests/Example.test.js"
ABSOLUTE = str(Path(__file__).resolve().parents[1] / FILE)
SPEC = "example.spec.js"


def browser_report(listing):
    def suite(name, project):
        return {"title": name, "specs": [{
            "file": SPEC, "title": "result", "id": name + "-" + project,
            "tests": [{
                "projectId": project, "expectedStatus": "passed",
                "status": "skipped" if listing else "expected",
                "results": [] if listing else [{"status": "passed"}],
            }],
        }]}

    return {
        "errors": [], "stats": {"expected": 0 if listing else 2, "skipped": 2 if listing else 0,
                                "flaky": 0, "unexpected": 0},
        "suites": [{"title": SPEC, "specs": [], "suites": [suite("one", "desktop"), suite("two", "mobile")]}],
    }


class WebDiscoveryTests(unittest.TestCase):
    def setUp(self):
        self.listed = [{"file": ABSOLUTE, "name": name} for name in ("plain", "group > nested > a > b")]
        self.report = {"testResults": [{"name": ABSOLUTE, "assertionResults": [
            {"title": "a > b", "ancestorTitles": ["group", "nested"], "fullName": "group nested a > b"},
            {"title": "plain", "ancestorTitles": [], "fullName": "plain"},
        ]}]}
        self.pairs = [(FILE, "group nested a > b"), (FILE, "plain")]
        self.browser_pairs = [("web/e2e/" + SPEC, "result")] * 2

    def test_order_is_irrelevant_and_literal_separators_are_retained(self):
        output = io.StringIO()
        with redirect_stdout(output):
            verify_discovery("web", self.listed, self.pairs, self.report)
            report = browser_report(False)
            report["suites"][0]["suites"].reverse()
            verify_discovery("e2e", browser_report(True), self.browser_pairs, report)
        self.assertEqual(output.getvalue().count(" 2 "), 2)
        self.assertNotIn("plain", output.getvalue())

    def test_dropping_one_test_from_a_file_or_substituting_another_is_rejected(self):
        report = deepcopy(self.report)
        report["testResults"][0]["assertionResults"].pop()
        with self.assertRaises(ValueError):
            verify_discovery("web", self.listed, self.pairs[:1], report)
        for change in ({"name": "changed"}, {"file": ABSOLUTE + "2"}, {"name": "group nested a > b"}):
            listing = [self.listed[0], {**self.listed[1], **change}]
            with self.assertRaises(ValueError):
                verify_discovery("web", listing, self.pairs, self.report)
        with self.assertRaises(ValueError):
            verify_discovery("web", self.listed, self.pairs[:1], self.report)

    def test_anonymous_browser_groups_retain_their_level(self):
        listing, report = browser_report(True), browser_report(False)
        for data in (listing, report):
            data["suites"][0]["suites"][0]["title"] = ""
        with redirect_stdout(io.StringIO()):
            verify_discovery("e2e", listing, self.browser_pairs, report)
        group = listing["suites"][0]["suites"][0]
        group["title"] = None
        with self.assertRaises(ValueError):
            verify_discovery("e2e", listing, self.browser_pairs, report)
        group["title"] = ""
        group["specs"][0]["title"] = ""
        with self.assertRaises(ValueError):
            verify_discovery("e2e", listing, self.browser_pairs, report)

    def test_browser_suite_project_and_spec_identity_cannot_be_swapped(self):
        for change in ("suite", "file", "project", "id", "skip", "execution", "count", "error"):
            with self.subTest(change=change), self.assertRaises(ValueError) as raised:
                listing = browser_report(True)
                group = listing["suites"][0]["suites"][1]
                spec = group["specs"][0]
                test = spec["tests"][0]
                if change == "suite":
                    group["title"] = "other"
                elif change == "file":
                    spec["file"] = "other.spec.js"
                elif change == "project":
                    test["projectId"] = "desktop"
                elif change == "id":
                    spec["id"] = "wrong"
                elif change == "skip":
                    test["expectedStatus"] = "skipped"
                elif change == "execution":
                    listing = browser_report(False)
                elif change == "count":
                    listing["stats"]["skipped"] = 1
                else:
                    listing["errors"] = [{"message": "private-fixture"}]
                verify_discovery("e2e", listing, self.browser_pairs, browser_report(False))
            self.assertNotIn("private-fixture", str(raised.exception))

    def test_same_browser_title_in_two_groups_still_requires_both(self):
        listing, report = browser_report(True), browser_report(False)
        report["suites"][0]["suites"].pop()
        report["stats"]["expected"] = 1
        with self.assertRaisesRegex(ValueError, "缺少通过记录 1"):
            verify_discovery("e2e", listing, self.browser_pairs[:1], report)
        report["suites"][0]["suites"].append(deepcopy(report["suites"][0]["suites"][0]))
        report["stats"]["expected"] = 2
        with self.assertRaises(ValueError):
            verify_discovery("e2e", listing, self.browser_pairs, report)

    def test_missing_duplicate_empty_and_invalid_lists_are_rejected(self):
        for listing in (None, [], {}, [{"name": "plain"}], [{"file": ABSOLUTE, "name": None}],
                        self.listed[:1], self.listed + [self.listed[0]]):
            with self.assertRaises(ValueError):
                verify_discovery("web", listing, self.pairs, self.report)
        for listing in (None, {}, [], {"suites": [None]}, {"suites": [], "errors": []}):
            with self.assertRaises(ValueError):
                verify_discovery("e2e", listing, self.browser_pairs, browser_report(False))
