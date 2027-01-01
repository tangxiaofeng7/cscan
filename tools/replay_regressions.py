"""Replay a trusted local fix's tests against its first parent and the fix.

This is an offline audit tool, never a PR job. It executes historical code.
Run only in a disposable checkout with trusted commits and installed dependencies.
"""

import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile

if __package__:
    from .check_compose import check_console
    from .check_regressions import MIN_VARIANTS, ROOT, inventory
    from .replay_go_fixtures import REPLAY_BASE, install_go_fixture
else:
    from check_compose import check_console
    from check_regressions import MIN_VARIANTS, ROOT, inventory
    from replay_go_fixtures import REPLAY_BASE, install_go_fixture


def original(path):
    return subprocess.check_output(["git", "show", f"{REPLAY_BASE}:{path}"], cwd=ROOT)


def replay_cases(current):
    cases = current.copy()
    for catalog in ("go", "web"):
        for line in original(f"tools/ci/{catalog}.tsv").decode("utf8").splitlines():
            key, _, suite, path, title = line.split("\t")
            if key not in current:
                raise ValueError(f"missing historical repair {key}")
            cases[key] = suite, path, title
    return cases


# These isolated tests were added later to reproduce a specific old behavior.
# Never copy current production code into either historical tree.
SUPPLEMENTAL_TESTS = {
    "0b755bc": "pkg/response/response_privacy_test.go",
    "d4f3768": "internal/model/builtin_seed_race_test.go",
    "3d4b761": "api/cmd/localconsole/main_test.go",
}


def snapshot(stage, revision, suite, tests):
    if suite == "e2e":
        paths, patterns = ["web", "VERSION"], ["web/e2e"]
    elif suite == "web":
        paths, patterns = ["web/src", "web/package.json", "web/vite.config.js", "VERSION"], ["web/src/tests"]
    else:
        paths = ["go.mod", "go.sum", "api", "internal", "pkg", "worker"]
        patterns = [p + "/*_test.go" for p in paths[2:]]
    include = patterns if tests else paths + [":(exclude)" + pattern for pattern in patterns]
    archive = subprocess.check_output(["git", "archive", revision, "--", *include], cwd=ROOT)
    subprocess.run(["tar", "-xf", "-"], input=archive, cwd=stage, check=True)


GO_CRASH = re.compile(
    r"panic:|fatal error:|runtime error:|signal:|exit status [1-9]|test timed out|"
    r"\bSIG(?:ABRT|BUS|KILL|SEGV|TERM)\b|WARNING: DATA RACE|race detected during execution of test",
    re.I,
)
GO_ENVIRONMENT = re.compile(
    r"setup failed|fixture (?:setup )?(?:failed|unavailable)|failed to set up|"
    r"no such file or directory|executable file not found|address already in use|"
    r"permission denied|access is denied|no space left|cannot allocate memory|resource temporarily unavailable|"
    r"connection refused|actively refused|network is unreachable|no such host|context deadline exceeded|"
    r"server selection (?:timeout|error)|i/o timeout|timed out waiting for|cannot connect to the docker daemon",
    re.I,
)
GO_LEGACY_ERROR = re.compile(r"(?m)^[ \t]*([\w.-]+_test\.go):([1-9]\d{0,8}):[ \t]+\S")
GO_FAILURE_CALL = re.compile(r"^\s*\w+\.(?:Fatal|Error)f?\s*\(")
GO_TRACE = re.compile(
    r"(?m)^[ \t]*([\w.-]+_test\.go:[1-9]\d*):[ \t]*\r?\n"
    r"[ \t]+Error Trace:[ \t]+([^\r\n]+\.go:\d+(?:\r?\n[ \t]+[^\r\n]+\.go:\d+)*)\r?\n"
    r"[ \t]+Error:[ \t]+\S"
)


def legacy_assertion(lines, name, test_dir):
    # Before OutputType, even t.Log had a file:line prefix. A testify
    # diagnostic spans events and identifies both the frame and the test.
    text = "".join(lines)
    for match in GO_TRACE.finditer(text):
        # With t.Helper, the reported call site can be the last frame.
        sites = [re.split(r"[/\\]", frame.strip())[-1] for frame in match[2].splitlines()]
        test = re.search(r"(?m)^[ \t]+Test:[ \t]+([^\r\n]+)", text[match.end():])
        if match[1] in sites and test and test[1].strip() == name:
            return True
    # Plain diagnostics have exactly the same prefix as t.Log. Check the
    # call in the selected package, never a path supplied by the process.
    for match in GO_LEGACY_ERROR.finditer(text):
        source = test_dir / match[1]
        if source.is_symlink():
            continue
        try:
            line = source.read_text(encoding="utf8").splitlines()[int(match[2]) - 1]
        except (OSError, ValueError, IndexError):
            continue
        if GO_FAILURE_CALL.match(line):
            return True
    return False


def go_outcome(events, package, title, exitcode, stderr, test_dir):
    """Validate one -run selection, including its ancestors and subtests."""
    if not all(isinstance(e, dict) for e in events):
        return "no-result"
    if any(e.get("Action") == "build-fail" or e.get("FailedBuild") for e in events):
        return "build-error"
    if exitcode not in (0, 1) or GO_CRASH.search(stderr) or GO_ENVIRONMENT.search(stderr):
        return "no-result"

    # The empty name tracks the package. A slash in a t.Run label does not
    # imply a separate run event for every intermediate path segment.
    active, paused, failures = set(), set(), set()
    finished = {}
    output = []
    legacy = {}
    typed = any(e.get("OutputType") for e in events)
    for event in events:
        action = event.get("Action")
        name = event.get("Test", "")
        if action == "build-output" and not active and not finished:
            continue
        if event.get("Package") != package or not isinstance(name, str):
            return "no-result"
        if action in ("start", "run"):
            if name in active or name in finished or (action == "start") != (name == ""):
                return "no-result"
            if name:
                parents = [name[:i] for i, ch in enumerate(name) if ch == "/"]
                if "" not in active or not (name == title or title in parents or title.startswith(name + "/")):
                    return "no-result"
                if parents and parents[0] not in active:
                    return "no-result"
                if any(parent in paused or parent in finished for parent in parents):
                    return "no-result"
                if title in parents and title not in active:
                    return "no-result"
            active.add(name)
            continue
        if name not in active:
            return "no-result"
        if action == "output":
            text = event.get("Output")
            if not isinstance(text, str):
                return "no-result"
            output.append(text)
            if not typed:
                legacy.setdefault(name, []).append(text)
            elif event.get("OutputType") == "error" and text.strip():
                if name != title and not name.startswith(title + "/"):
                    return "no-result"
                failures.add(name)
        elif name and action in ("attr", "artifacts"):
            continue
        elif name and action == "pause" and name not in paused:
            paused.add(name)
        elif name and action == "cont" and name in paused:
            paused.remove(name)
        elif action in ("pass", "fail") and name not in paused:
            if any(other != name and (not name or other.startswith(name + "/")) for other in active):
                return "no-result"
            if not typed and action == "fail" and name not in failures:
                if (name == title or name.startswith(title + "/")) and legacy_assertion(
                        legacy.get(name, ()), name, test_dir):
                    failures.add(name)
            if (action == "fail") != (name in failures):
                return "no-result"
            active.remove(name)
            finished[name] = action
            if action == "fail":
                failures.update(parent for parent in active if not parent or name.startswith(parent + "/"))
        else:
            return "no-result"

    expected = "pass" if exitcode == 0 else "fail"
    if active or finished.get(title) != expected or finished.get("") != expected:
        return "no-result"
    # Output can be split across events, even after the target's terminal event.
    transcript = "".join(output)
    if GO_CRASH.search(transcript) or (exitcode and GO_ENVIRONMENT.search(transcript)):
        return "no-result"
    return expected


def run_go(stage, path, title, env):
    pattern = "/".join("^" + re.escape(part) + "$" for part in title.split("/"))
    try:
        result = subprocess.run(
            ["go", "test", "-mod=readonly", "-trimpath", "-vet=off", "-tags=localconsole", "-count=1", "-run", pattern,
             "-json", "./" + path], cwd=stage, env=env, capture_output=True, timeout=300,
        )
        events = [json.loads(line) for line in result.stdout.splitlines()]
    except (ValueError, RecursionError, subprocess.TimeoutExpired):
        return "no-result"
    return go_outcome(events, "cscan/" + path, title, result.returncode, result.stderr.decode(errors="replace"),
                      stage / path)


# The fix's original unit tests may depend on a newly extracted module that
# doesn't exist in its parent. Test the same public behavior on both snapshots.
WEB_HISTORY_CASES = {
    **dict.fromkeys(("cc804a2", "65edd30", "7c99484", "768ce26", "e9af0e0", "8fe2e12"),
                    "web/src/tests/HistoricalReceipts.test.js"),
    "51d845e": "web/src/tests/OrganizationNames.test.js",
    "6879e7d": "web/src/tests/HistoricalRefresh.test.js",
    "0d3a794": "web/src/tests/HistoricalRefresh.test.js",
}
WEB_ASSERTION = re.compile(r"^(?:AssertionError:|Error: (?:expected |expect\(|promise |Unable to get ))", re.I)
WEB_ASSERTION_COUNT = re.compile(r"^(?:AssertionError|Error): expected (?:any )?number of assertions?\b", re.I)


def web_outcome(data, target, title, exitcode, *, selection=None):
    files = data["testResults"]
    if len(files) != 1 or Path(files[0]["name"]).resolve() != target.resolve():
        return "no-result"
    matches = [row for row in files[0]["assertionResults"] if title in row["fullName"]]
    if not matches or any(row["status"] not in ("failed", "passed") for row in matches):
        return "no-result"
    if any(row.get("failureMessages") != [] for row in matches if row["status"] == "passed"):
        return "no-result"
    # The same -t filter can select different variants on the two revisions.
    names = {row["fullName"] for row in matches}
    if len(names) != len(matches) or (selection and names != selection):
        return "no-result"
    failed = [row for row in matches if row["status"] == "failed"]
    if data["numFailedTests"] != len(failed) or data["numPassedTests"] != len(matches) - len(failed):
        return "no-result"
    if failed and exitcode == 1 and data["success"] is False:
        # Missing imports, setup errors and timeouts are not regression evidence.
        for row in failed:
            messages = row["failureMessages"]
            if not messages or not all(WEB_ASSERTION.match(msg) and not WEB_ASSERTION_COUNT.match(msg)
                                       for msg in messages):
                return "no-result"
    elif failed or exitcode != 0 or data["success"] is not True:
        return "no-result"
    if selection is not None:
        selection.update(names)
    return "fail" if failed else "pass"


def run_web(stage, path, title, env, key=None, *, selection=None):
    if key == "57fbba3":
        # This branch observes the original value left in the DOM. Another
        # branch throws a clipboard exception before it reaches any assertion.
        title += " fallback"
    if key in WEB_HISTORY_CASES:
        path, title = WEB_HISTORY_CASES[key], key
        with (stage / path).open("xb") as dest:
            dest.write(original(path))
    report = stage / "report.json"
    result = subprocess.run(
        ["node", str(ROOT / "web/node_modules/vitest/vitest.mjs"), "run",
         Path(path).relative_to("web").as_posix(), "--maxWorkers=1", "-t", re.escape(title),
         "--reporter=json", "--outputFile=" + str(report)],
        cwd=stage / "web", env=env, capture_output=True, timeout=120,
    )
    if not report.exists():
        return "no-report"
    return web_outcome(json.loads(report.read_text(encoding="utf-8")), stage / path, title, result.returncode,
                       selection=selection)


def run_browser(stage, path, title, env, key, *, selection=None):
    report = stage / "browser.json"
    env = {**env, "PLAYWRIGHT_JSON_OUTPUT_FILE": str(report), "CSCAN_E2E_PORT": "19961",
           "npm_config_offline": "true"}
    result = subprocess.run(
        ["node", str(ROOT / "web/node_modules/@playwright/test/cli.js"), "test",
         Path(path).relative_to("web").as_posix(), "--grep", re.escape(title),
         "--retries=0", "--reporter=json"], cwd=stage / "web", env=env, capture_output=True, timeout=280,
    )
    if not report.exists():
        return "no-report"
    data = json.loads(report.read_text(encoding="utf-8"))
    return browser_outcome(data, path, title, result.returncode, MIN_VARIANTS.get(key, 1), selection=selection)


def browser_outcome(data, path, title, exitcode, count, *, selection=None):
    stats = data["stats"]
    if data["errors"] or stats["flaky"] or stats["skipped"]:
        return "no-result"
    specs = [spec for suite in data["suites"] for spec in suite["specs"]]
    names = {spec["title"] for spec in specs}
    if len(names) != count or len(specs) != count or (selection and names != selection):
        return "no-result"
    failed = 0
    for spec in specs:
        if ("web/e2e/" + spec["file"] != path or title not in spec["title"] or len(spec["tests"]) != 1):
            return "no-result"
        test = spec["tests"][0]
        if test["expectedStatus"] != "passed" or test["projectId"] != "chromium" or len(test["results"]) != 1:
            return "no-result"
        run = test["results"][0]
        if type(run.get("retry")) is not int or run["retry"] != 0:
            return "no-result"
        if run["status"] == "passed" and test["status"] == "expected" and run.get("errors") == []:
            continue
        # Stack traces can contain the matcher name even on a setup failure.
        if run["status"] != "failed" or test["status"] != "unexpected" or len(run["errors"]) != 1:
            return "no-result"
        message = re.sub(r"\x1b\[[0-9;]*m", "", run["errors"][0]["message"])
        if not re.match(r"^Error: expect\(locator\)\.to(?:Have|Contain)Text\(", message):
            return "no-result"
        failed += 1
    if stats["unexpected"] != failed or stats["expected"] != count - failed or exitcode != int(bool(failed)):
        return "no-result"
    if selection is not None:
        selection.update(names)
    return "fail" if failed else "pass"


def run_static(revision, path, title, env):
    if (path, title) == ("windows", "launcher"):
        with tempfile.TemporaryDirectory() as work:
            launcher = Path(work) / "dev.ps1"
            launcher.write_bytes(subprocess.check_output(["git", "show", revision + ":dev.ps1"], cwd=ROOT))
            result = subprocess.run(
                ["pwsh", "-NoProfile", "-NonInteractive", "-File", str(ROOT / "tools/test_dev_launcher.ps1"),
                 str(launcher)], cwd=work, env=env, capture_output=True, timeout=30,
            )
            return {(0, b"DEV_LAUNCHER_PASSED"): "pass", (1, b"DEV_LAUNCHER_ASSERTION_FAILED"): "fail"}.get(
                (result.returncode, result.stdout.strip()), "no-result")
    if (path, title) != ("docker", "compose"):
        return "no-result"
    source = subprocess.check_output(["git", "show", revision + ":docker/console/compose.yaml"], cwd=ROOT)
    raw = subprocess.check_output(
        ["docker", "compose", "-f", "-", "config", "--format", "json", "--no-env-resolution"],
        cwd=ROOT, input=source, env=env, stderr=subprocess.PIPE, timeout=30,
    )
    config = json.loads(raw)
    try:
        check_console(config)
    except ValueError:
        return "fail"
    return "pass"


def replay(key, suite, path, title, env):
    # Use a separate tree even for the positive control to avoid artifacts
    # crossing runs. Node resolves dependencies from the parent web directory.
    directory = ROOT / "web" if suite in ("web", "e2e") else None
    selection = set()
    for revision in (key + "^", key):
        if suite == "static":
            yield run_static(revision, path, title, env)
            continue
        with tempfile.TemporaryDirectory(dir=directory, prefix=".replay-") as temp:
            stage = Path(temp)
            snapshot(stage, revision, suite, tests=False)
            if suite == "go":
                fixture = install_go_fixture(stage, key)
                if fixture:
                    yield run_go(stage, *fixture, env)
                    continue
            # The new WriteJSON function is absent in the parent. Its tests
            # cannot compile there. Use only the existing Error API on both.
            if key != "0b755bc":
                snapshot(stage, key, suite, tests=True)
            if key in SUPPLEMENTAL_TESTS:
                relative = SUPPLEMENTAL_TESTS[key]
                with (stage / relative).open("xb") as dest:
                    dest.write(original(relative))
            if suite == "web":
                yield run_web(stage, path, title, env, key, selection=selection)
            elif suite == "e2e":
                yield run_browser(stage, path, title, env, key, selection=selection)
            else:
                yield run_go(stage, path, title, env)


def audit_passes(results, expected):
    """Keep every historical fix in the denominator, even unbuildable parents."""
    if not expected or results.keys() != set(expected):
        return False
    if any(after != "pass" or before not in ("pass", "fail", "no-result", "build-error")
           for before, after in results.values()):
        return False
    return 100 * sum(before == "fail" for before, _ in results.values()) >= 98 * len(results)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("suite", choices=("web", "go", "e2e", "static", "audit"))
    parser.add_argument("commits", nargs="*")
    parser.add_argument("--disposable-mongo-port", type=int)
    args = parser.parse_args()
    env = {name: value for name, value in os.environ.items() if not name.upper().startswith("CSCAN_")}
    env.update(GOPROXY="off", GOTOOLCHAIN="local", CI="true")
    audit = args.suite == "audit"
    if audit and args.commits:
        parser.error("audit must include the entire local history")
    if args.suite == "go" or audit:
        port = args.disposable_mongo_port
        if not port or not 1024 <= port <= 65535 or port == 27017:
            parser.error("provide a disposable loopback MongoDB port, never a shared server")
        env.update(CSCAN_TEST_MONGO_PORT=str(port),
                   CSCAN_TEST_MONGO_URI=f"mongodb://127.0.0.1:{port}/?directConnection=true")
    try:
        historical = replay_cases(inventory()["local"])
    except (ValueError, subprocess.CalledProcessError) as error:
        parser.error(f"original replay catalog unavailable (requires trusted local history): {error}")
    cases = {k: v for k, v in historical.items() if audit or v[0] == args.suite}
    requested = args.commits or list(cases)
    if len(set(requested)) != len(requested):
        parser.error("duplicate commit")
    if not set(requested) <= cases.keys():
        parser.error("unknown commit for this suite")
    results = {}
    for key in requested:
        try:
            before, after = replay(key, *cases[key], env)
        except (subprocess.SubprocessError, ValueError, OSError) as exc:
            before, after = "error", type(exc).__name__
        print(key, before, after, flush=True)
        results[key] = before, after
    detected = sum(pair == ("fail", "pass") for pair in results.values())
    print(f"red/green {detected}/{len(requested)}")
    if audit:
        return int(not audit_passes(results, cases))
    return int(detected != len(requested))


if __name__ == "__main__":
    sys.exit(main())
