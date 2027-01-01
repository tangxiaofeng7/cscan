"""Check the repository's own exclusions without reading private file contents."""

from pathlib import Path
import subprocess
import unittest


ROOT = Path(__file__).resolve().parents[1]


class WorkspacePrivacy(unittest.TestCase):
    def test_index_does_not_override_repository_exclusions(self):
        # git add -f and already tracked files bypass .gitignore on checkout.
        # Avoid global excludes and do not publish private paths in CI logs.
        result = subprocess.check_output(
            ["git", "ls-files", "-z", "--cached", "--ignored", "--exclude-from=.gitignore"], cwd=ROOT)
        self.assertEqual(result.count(b"\0"), 0, "tracked files match the repository's root .gitignore")

    def test_local_artifacts_are_ignored_but_sample_env_is_reviewable(self):
        private = {
            ".env", ".envrc", ".env.local", "web/.env.production", "api/.ENV.local",
            "web/..env.swp", "api/.env~", "logs/run.log.2", "web/test-results/run.json",
            "review/full-acceptance-20000101/run.json", "review/full-acceptance-20000101.zip",
            "web/.replay-example/web/src/main.js", "output/fixture.json",
        }
        paths = sorted(private | {".env.example", "web/.env.sample", ".env.template"})
        ignored = subprocess.run(
            ["git", "-c", "core.ignorecase=false", "check-ignore", "-z", "--no-index", "--stdin"],
            cwd=ROOT, input=("\0".join(paths) + "\0").encode(), capture_output=True, check=True)
        self.assertEqual(set(ignored.stdout.decode().split("\0")) - {""}, private)

    def test_build_contexts_exclude_private_inputs_and_replay_copies(self):
        # Check explicit patterns only. Git and Docker handle globs differently.
        common = {"**/.[eE][nN][vV]", "**/.[eE][nN][vV].*", "**/.envrc", "**/*.log", "**/*.log.[0-9]*"}
        for context, extra in ((".", {"review", "output", "web/.replay-*"}), ("web", {".replay-*"})):
            with self.subTest(context=context):
                lines = (ROOT / context / ".dockerignore").read_text(encoding="utf-8").splitlines()
                rules = {line.strip().strip("/") for line in lines}
                self.assertFalse((common | extra) - rules, "missing private build context exclusions")
