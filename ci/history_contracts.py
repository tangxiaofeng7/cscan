"""Historical data for the regular documentation and native build checks."""

import os
import unittest

from ci import backout
from tools.check_docs import table_overflows
from tools import check_compose, test_build_contracts


class HistoricalContracts(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.repo = os.environ.get("CSCAN_HISTORY_REPO") or backout.ROOT
        cls.ids = backout.git(cls.repo, "rev-list", backout.BASELINE).decode().splitlines()

    def pair(self, revision, path):
        matches = [sha for sha in self.ids if sha.startswith(revision)]
        self.assertEqual(len(matches), 1, f"{revision}: unique repair and complete history required")
        sha = matches[0]
        return tuple(backout.blobs(self.repo, [sha + "^:" + path, sha + ":" + path]))

    def test_markdown_column_loss(self):
        # The commit titled "fix" actually introduced the error. The next
        # release fixed it. Check both boundaries without double counting it.
        before, broken = self.pair("d7a2378", "README.md")
        still_broken, repaired = self.pair("8f52b55", "README.md")
        for source in (before, repaired):
            self.assertEqual(list(table_overflows(source.splitlines())), [])
        for source in (broken, still_broken):
            self.assertIn((3, 4), [(width, actual) for _, width, actual in table_overflows(source.splitlines())])

    def test_native_build_dependencies(self):
        check = test_build_contracts.BuildContracts().assert_native_dependencies
        for revision, image in (("2fcdb5b", "worker"), ("2f7db04", "rpc")):
            with self.subTest(revision=revision):
                before, fixed = self.pair(revision, "docker/Dockerfile." + image)
                with self.assertRaisesRegex(AssertionError, "libpcap-dev"):
                    check(before)
                check(fixed)

    def test_development_port_exposure(self):
        before, fixed = self.pair("a90b1ba", "docker-compose.dev.yaml")
        # Render each audited Compose document on stdin. No images, containers,
        # historical scripts or personal .env file are used.
        def render(data):
            return check_compose.render_compose(backout.ROOT, "-", source=data.encode("utf8"))

        unsafe = render(before)
        with self.assertRaisesRegex(ValueError, "回环地址"):
            check_compose.check_development(unsafe)
        check_compose.check_development(render(fixed))
