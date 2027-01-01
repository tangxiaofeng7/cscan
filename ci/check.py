"""Fail on missing regression tests, silent skips and loss of existing checks."""

import argparse
import json
import os
import re
import subprocess
import sys
from collections import Counter, defaultdict, deque
from pathlib import Path

import backout


ROOT = backout.ROOT
LEDGER = ROOT / "ci/history.tsv"
REVIEWED = ROOT / "ci/reviewed.tsv"
BRANCH = ROOT / "ci/branch.tsv"
BRANCH_TIP = "f63294b6bfa917789b874fb39f44dbcd9604cbed"
MIN_REPAIRS = 98
DIRECT = {"go", "web", "browser", "static"}
STATIC = {"vet", "gofmt", "errcheck", "build", "markdown", "cgo", "preview", "compose", "launcher"}
KINDS = DIRECT | {"backout", "unclear", "gap", "other", "duplicate"}
REPAIR = re.compile(r"fix|(?<!de)bug|regress|修复|纠正|解决|修正|回归|死锁|崩溃|导致|未正确", re.I)
FALSE_MATCHES = {"194f327", "3318e0b", "bd438fd"}
# The reviewed blocks here lack a repeated short-declaration binding or a
# stable anchor. They still need a successful exact relocation experiment.
EXACT_ONLY = {
    "91bbb84", "174ab72", "7e29777", "e8b278e", "b2e5f74",
    "eca0acd", "16c43eb", "5a0e6a5",
}

# go test -run succeeds when no tests match. Require every audited
# before/after control, including the subtests within a still-present suite.
GO_CONTROLS = {
    ("ci/historytest", "TestHistoricalTypes"): "4d08fcb 1b7b962 2a1d664",
    ("ci/historytest", "TestHistoricalPrintf"): "0e439e8 1618cd3",
    ("ci/historytest", "TestHistoricalDeclarations"): "931f48c b02f18b",
    ("ci/historytest", "TestHistoricalFormatting"):
        "73987de 9ae3f53 6538d1c 20a9c2e 69a4bd8 a70065b 65832df 40c737f 64bca03 24badcb aa2389e",
    ("ci/privacy", "TestHistoricalPrivacy"): "a77a848 07253ec 864256f a347e28 0e79ee9 40fcb6b",
    ("tools/guardrails", "TestHistoricalInventoryBoundary"): "fe46676",
    ("tools/guardrails", "TestHistoricalTaskBoundary"): "07fed39",
    ("tools/guardrails", "TestHistoricalEncoding"): "d248917 810c925 2b6cb3c 32dbf79",
    ("tools/guardrails", "TestHistoricalLifecycle"):
        "9c25f1a 9dd7a1f 6d930e5 20341ac 5842118 85164ca 091b059 4c2648f "
        "92d8ba7 66e15dc 6baede0 d7f89b4 2d05677 e139455 797efe6 eac04d1 598b0a7 0a88b8c",
}

# -race is a separate build. A passing test in the ordinary suite cannot
# substitute for a missing race test. Keep the required scenarios here and
# allow additional tests in each package as the suites grow.
RACE_CASES = {
    "race-core": {
        "pkg/cache": (
            "TestInvalidatedFillCannotOverwriteNewSummary "
            "TestInvalidatedFillCannotOverwriteNewSummary/delete "
            "TestInvalidatedFillCannotOverwriteNewSummary/clear"
        ),
        "internal/logprivacy": "TestLogPrivacy",
        "pkg/notify": "TestAsyncNotificationAfterRequestEnds TestSMTPHandshakeCancellation",
    },
    "race-api": {
        "api/internal/handler/worker":
            "TestWorkerConnectionOwnership TestWorkerConnectionConcurrentReplacement "
            "TestWorkerConnectionRenameDelivery TestWorkerConnectionMessagePrivacy "
            "TestWorkerConnectionCloseStopsEnqueue "
            "TestWorkerConnectionOwnership/same_name TestWorkerConnectionOwnership/renamed "
            "TestWorkerConnectionOwnership/conflicts TestWorkerConnectionRenameDelivery/ready "
            "TestWorkerConnectionRenameDelivery/full TestWorkerConnectionRenameDelivery/closed "
            "TestWorkerConnectionRenameDelivery/occupied",
    },
    "race-worker": {
        "worker/internal/worker":
            "TestWSAuthenticationAfterClose TestWSReadPumpYieldsDuringAuthentication "
            "TestWSQueueBackpressure TestWSWritesAreSerialized TestWSWriteFailureStartsReconnect "
            "TestResultQueueSurvivesReplacement TestResultQueueBoundsStoredFields "
            "TestResultQueueSameTick TestResultQueueRetainsUnconfirmedRecords "
            "TestIdleQueueWakesWithoutPolling TestAsyncWriterDeadline "
            "TestWorkerPeriodicRequestsDoNotRetry TestWorkerPullTaskSlotCheckWithQueue "
            "TestWorkerPullTaskSlotDuringResize TestWorkerClosesDatabasePools "
            "TestOwnedControlCancellation TestTaskLoggerLifetime TestTaskLoggerLifetimeWithoutDatabase "
            "TestWSWriteFailureStartsReconnect/deadline TestWSWriteFailureStartsReconnect/queued "
            "TestWSWriteFailureStartsReconnect/ping TestWorkerPullTaskSlotCheckWithQueue/queue "
            "TestWorkerPullTaskSlotCheckWithQueue/channel",
    },
}


def ledger(text):
    cases = {}
    for n, line in enumerate(text.splitlines(), 1):
        key, label, kind, target, title = line.split("\t")
        if (key in cases or not re.fullmatch(r"[0-9a-f]{7,40}|#[1-9]\d*", key)
                or any(not field or field != field.strip() for field in (label, target, title))
                or kind not in KINDS):
            raise ValueError(f"invalid or duplicate history record on line {n}")
        if kind == "static" and (target not in STATIC or title != "-"):
            raise ValueError(f"{key}: unknown static gate {target}")
        if kind in {"backout", "unclear", "gap", "other"} and (target, title) != ("-", "-"):
            raise ValueError(f"{key}: unexpected test selector")
        if kind in {"go", "web", "browser"} and (not target.strip("- ") or not title.strip("- ")):
            raise ValueError(f"{key}: missing test selector")
        if kind in {"backout", "unclear"} and key.startswith("#"):
            raise ValueError(f"{key}: need a repair commit")
        cases[key] = kind, target, title
    for key, (kind, target, title) in cases.items():
        if kind == "duplicate" and (title != "-" or target not in cases or cases[target][0] in {"other", "duplicate"}):
            raise ValueError(f"{key}: invalid link to {target}")
    if not cases:
        raise ValueError("empty regression history")
    return cases


def compare(previous, cases):
    for key, (kind, target, name) in previous.items():
        if key not in cases:
            raise ValueError(f"{key}: removed from history")
        new, gate, selector = cases[key]
        if ((kind in DIRECT | {"backout", "gap"} and new in {"other", "duplicate", "unclear"})
                or (kind in DIRECT and new not in DIRECT)
                or (kind == "backout" and new not in DIRECT | {"backout"})
                or (kind == "static" and new == "static" and target != gate)
                or (kind == new == "go" and target == gate and name.startswith(selector + "/"))
                or (kind in {"go", "web", "browser"} and new == "static")):
            raise ValueError(f"{key}: lost existing {kind} protection")


def check_tables(text):
    """GFM silently discards extra cells. Ignore fences and escaped pipes."""
    width = header = 0
    fence = None
    for line_no, raw in enumerate(text.splitlines(), 1):
        marker = re.match(r"^ {0,3}(`{3,}|~{3,})", raw)
        if marker:
            if not fence:
                fence = marker[1]
            elif marker[1].startswith(fence) and not raw[marker.end():].strip():
                fence = None
        if marker or fence or not raw.strip():
            width = header = 0
            continue
        cells = re.split(r"(?<!\\)\|", raw.strip())
        if not cells[0]:
            cells.pop(0)
        if cells and not cells[-1]:
            cells.pop()
        if width:
            if len(cells) > width:
                raise ValueError(f"table row {line_no} has {len(cells)} cells for {width} columns")
        elif header == len(cells) and "|" in raw and all(re.fullmatch(r":?-+:?", s.strip()) for s in cells):
            width = header
        else:
            header = len(cells)


def coverage(cases, minimum=MIN_REPAIRS):
    counts = Counter(case[0] for case in cases.values())
    direct = sum(counts[k] for k in DIRECT)
    protected = direct + counts["backout"]
    total = protected + counts["gap"]
    if not total or 100 * protected < minimum * total:
        raise ValueError(f"historical records with a CI check: {protected}/{total}, minimum {minimum}%")
    return direct, protected, total


def coverage_rows(cases, branch):
    """Render the same denominators in the CI summary and the audit table."""
    upstream = {key: case for key, case in cases.items() if not key.startswith("#")}
    issues = {key: case for key, case in cases.items() if key.startswith("#")}
    coverage(cases, 90)  # Preserve the original floor including issue reports.
    for label, records, minimum in (
        ("上游提交", upstream, MIN_REPAIRS), ("本地提交", branch, MIN_REPAIRS),
        ("两段历史合计", upstream | branch, MIN_REPAIRS), ("独立议题，单列", issues, 0),
    ):
        direct, protected, total = coverage(records, minimum)
        yield (f"| {label} | {direct} / {total}（{direct/total:.2%}） | {protected-direct} | "
               f"{total-protected} | {protected} / {total}（{protected/total:.2%}） |")


def revisions(repo, cases, reviewed=None):
    # Resolve within the historical sample. Future commits in a fork must
    # neither satisfy a missing record nor invalidate an old abbreviation.
    commits = backout.git(repo, "rev-list", backout.BASELINE).decode().splitlines()
    seen = set()

    def resolve(key):
        matches = [commit for commit in commits if commit.startswith(key)]
        if len(matches) != 1 or matches[0] in seen:
            raise ValueError(f"{key}: expected one unique reachable commit")
        seen.add(matches[0])
        return matches[0]

    for key, (kind, _, _) in cases.items():
        if key.startswith("#"):
            continue
        commit = resolve(key)
        if kind in {"backout", "unclear"} or commit[:7] in backout.SUPPLEMENTAL:
            yield commit
    if reviewed is not None:
        # Keep the non-repair decisions auditable too. A new finding has
        # to move from this file into the incident ledger exactly once.
        for number, row in enumerate(reviewed.splitlines(), 1):
            reason, ids = row.split("\t")
            if not reason.strip() or not re.fullmatch(r"[0-9a-f]{7,40}( [0-9a-f]{7,40})*", ids):
                raise ValueError(f"invalid reviewed group on line {number}")
            for key in ids.split():
                resolve(key)
        missing = set(commits) - seen
        if missing:
            raise ValueError(f"unreviewed upstream commits: {sorted(missing)}")
        print(f"Verified one classification for each of {len(seen)} upstream commits.")


def unreviewed(repo, revision_range, cases):
    # Fixes can hide in a feature commit's body. Do not print untrusted
    # commit messages in the Actions summary or parse body lines as IDs.
    log = backout.git(repo, "log", "--no-merges", "-z", "--format=%H%x00%B", revision_range)
    if not log:
        return
    fields = log.decode("utf8", errors="replace").removesuffix("\0").split("\0")
    for commit, message in zip(fields[::2], fields[1::2], strict=True):
        if not re.fullmatch("[0-9a-f]{40}", commit):
            raise ValueError("malformed Git log")
        if (REPAIR.search(message) and commit[:7] not in FALSE_MATCHES
                and not any(commit.startswith(key) for key in cases)):
            yield commit


def branch_records(cases, branch, commits, previous=()):
    keys = sorted(key for key in (*cases, *branch) if not key.startswith("#"))
    if (any(b.startswith(a) for a, b in zip(keys, keys[1:]))
            or any(key.startswith("#") or row[0] in {"backout", "unclear"} for key, row in branch.items())):
        raise ValueError("invalid or overlapping local commit records")
    # A squash merge can make the original branch tip unreachable. Its
    # regression tests must still run and its ledger must still be compared.
    retained = set(previous)
    if BRANCH_TIP in commits:
        ids = backout.git(ROOT, "rev-list", backout.BASELINE + ".." + BRANCH_TIP).decode().splitlines()
        seen = set()
        for commit in ids:
            matches = [key for key in branch if commit.startswith(key)]
            if len(matches) != 1 or matches[0] in seen:
                raise ValueError(f"expected one local classification for {commit}")
            seen.add(matches[0])
        retained.update(seen)
    elif not retained:
        # Initial adoption after a squash. The original commits may be gone.
        # Subsequent changes are still compared against this checked-in ledger.
        return
    # Keep the audited range fixed, but allow future repairs without moving
    # its tip. New entries must resolve uniquely in the actual branch.
    for key in branch.keys() - retained:
        if sum(commit.startswith(key) for commit in commits) != 1:
            raise ValueError(f"{key}: expected one new local commit in branch history")


def verify_rename_controls(cases, renamed):
    required = {key for key, row in cases.items() if row[0] == "backout"}
    exact = {key for key in required if not any(sha.startswith(key) for sha in renamed)}
    if exact != EXACT_ONLY & required:
        raise ValueError(f"review changed rename coverage, exact-only controls: {sorted(exact)}")
    print(f"Moved-block controls passed for {len(required)} backout-only fixes, "
          f"including {len(required - exact)} with renamed local variables.")


def history(cases, branch, repo, base):
    # First adoption has no previous ledger. Other Git failures must not
    # silently disable the comparison on subsequent PRs and merge commits.
    if backout.git(repo, "rev-parse", "--is-shallow-repository").strip() == b"true":
        raise ValueError("history needs a full clone. Use --repo <full-clone> or fetch-depth: 0")
    if not base or base == "0" * 40:
        base = "HEAD^"
    elif not re.fullmatch("[0-9a-f]{40}", base):
        raise ValueError("expected a full base commit SHA")
    previous_branch = {}
    for path, current in ((LEDGER, cases), (BRANCH, branch)):
        name = path.relative_to(ROOT).as_posix()
        # An external mirror supplies upstream objects only, never the PR base.
        if backout.git(ROOT, "ls-tree", base, "--", name):
            previous = ledger(backout.git(ROOT, "show", base + ":" + name).decode())
            compare(previous, current)
            if path == BRANCH:
                previous_branch = previous
    commits = backout.git(ROOT, "rev-list", backout.BASELINE + "..HEAD").decode().splitlines()
    branch_records(cases, branch, commits, previous_branch)
    missing = list(unreviewed(repo, backout.BASELINE, cases))
    if missing:
        raise ValueError(f"unclassified repairs in audited history: {missing}")
    for doc in [*ROOT.glob("README*.md"), ROOT / "ci/README.md"]:
        check_tables(doc.read_text("utf8"))
    renamed = backout.check(repo, list(revisions(repo, cases, REVIEWED.read_text("utf8"))))
    verify_rename_controls(cases, renamed)
    print("\n### 历史修复检查\n")
    print("| 来源 | 直接检查 | 仅防原代码回退 | 未覆盖 | 合计有检查 |")
    print("| --- | ---: | ---: | ---: | ---: |")
    for row in coverage_rows(cases, branch):
        print(row)
    print("\n映射只代表存在相应检查，无法推算实际预防率。旧代码回退检查可能漏掉等价改写。")
    gaps = [k for k, row in (cases | branch).items() if row[0] == "gap" and not k.startswith("#")]
    if gaps:
        print("\n未覆盖的修复提交 " + " ".join(gaps))
    pending = list(unreviewed(ROOT, backout.BASELINE + "..HEAD", cases | branch))
    if pending:
        print(f"\n另有 {len(pending)} 个提交待复核，未计入上表。")
        print(" ".join(commit[:12] for commit in pending))


def go_events(lines):
    running, finished, packages = set(), set(), set()
    problems = []
    diagnostics = defaultdict(lambda: deque(maxlen=12))
    for line in lines:
        event = json.loads(line)
        package, action = event.get("Package"), event["Action"]
        test = event.get("Test")
        item = package, test
        output = event.get("Output", "").rstrip()
        if action == "build-output" or event.get("FailedBuild"):
            print("build |", output, file=sys.stderr)
        elif action == "output":
            # Keep source locations and rule names. Never echo application logs,
            # raw assertion values or Actions workflow commands.
            if package == "cscan/ci/privacy":
                diagnostics[item].append(output)
            elif location := re.search(r"[\w./\\-]+\.go:\d+", output):
                diagnostics[item].append(location[0])
        if action in ("fail", "build-fail") or (action == "skip" and test):
            problems.append(f"{package} {test}: {action}")
            for message in diagnostics.pop(item, []):
                print("test |", message, file=sys.stderr)
            continue
        if not test:
            if action == "pass":
                packages.add(package)
            continue
        if action == "run":
            if item in running or item in finished:
                raise ValueError(f"duplicate run {item}")
            # A slash may also be part of a table entry (e.g. an HTTP path).
            # Only the top-level test is guaranteed to have its own events.
            if "/" in test and (package, test.partition("/")[0]) not in running:
                raise ValueError(f"subtest without running parent {item}")
            running.add(item)
        elif action == "pass":
            if item not in running:
                raise ValueError(f"pass without run {item}")
            running.remove(item)
            finished.add(item)
            diagnostics.pop(item, None)
    if problems:
        raise ValueError("\n".join(problems))
    if running or any(pkg not in packages for pkg, _ in finished):
        raise ValueError("incomplete Go test stream")
    return [(pkg.removeprefix("cscan/"), name) for pkg, name in finished]


def verify_go_controls(cases, results):
    required = {(package, name + "/" + commit) for (package, name), ids in GO_CONTROLS.items()
                for commit in ids.split()}
    missing = required - set(results)
    if not required or missing:
        raise ValueError(f"missing historical Go controls: {sorted(missing)}")
    for _, path in required:
        if path.split("/")[1] not in cases:
            raise ValueError(f"historical control missing from upstream ledger: {path}")
    print(f"Verified {len(required)} historical Go comparisons.")


def verify_race(group, results):
    required = {(pkg, name) for pkg, tests in RACE_CASES[group].items() for name in tests.split()}
    missing = required - set(results)
    if not required or missing:
        raise ValueError(f"missing {group} tests: {sorted(missing)}")
    print(f"{group}: verified {len(required)} required tests in {len(results)} passing results.")


def vitest(report):
    results = []
    for suite in report["testResults"]:
        if suite["status"] != "passed" or not suite["assertionResults"]:
            raise ValueError(f"failed or empty suite {suite['name']}")
        for case in suite["assertionResults"]:
            if case["status"] != "passed" or case["failureMessages"]:
                raise ValueError(f"test did not pass: {case['fullName']}")
            results.append((Path(suite["name"]).name.removesuffix(".test.js"), case["title"]))
    if not report["success"] or len(results) != report["numTotalTests"] or len(results) != report["numPassedTests"]:
        raise ValueError("incomplete Vitest report")
    return results


def playwright(report):
    def visit(suite):
        for spec in suite.get("specs", []):
            if not spec["ok"] or not spec["tests"]:
                raise ValueError(f"failed or empty spec {spec['title']}")
            for test in spec["tests"]:
                attempts = test["results"]
                if (test["status"] != "expected" or test["expectedStatus"] != "passed"
                        or len(attempts) != 1 or attempts[0]["status"] != "passed"
                        or attempts[0]["retry"] or attempts[0]["errors"]):
                    raise ValueError(f"failed, retried or skipped spec {spec['title']}")
                yield Path(spec["file"]).name.removesuffix(".spec.js"), spec["title"]
        for child in suite.get("suites", []):
            yield from visit(child)

    results = list(visit(report))
    if report["errors"] or len(results) != report["stats"]["expected"]:
        raise ValueError("incomplete Playwright report")
    return results


def verify(cases, suite, results):
    if not results:
        raise ValueError(f"empty {suite} results")
    if suite == "go" and ("ci/privacy", "TestAPIPrivacy") not in results:
        raise ValueError("API privacy checks did not run")
    for key, (kind, target, title) in cases.items():
        if suite != kind:
            continue
        matches = [name for file, name in results if file == target and
                   (name == title if suite == "go" else name.startswith(title))]
        if len(matches) != 1:
            raise ValueError(f"{key}: expected one passing {target} / {title}, found {len(matches)}")
    print(f"{suite}: {len(results)} test results verified")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("suite", choices=["history", "go-history", "go", "web", "browser", *RACE_CASES])
    parser.add_argument("file", type=Path, nargs="?")
    parser.add_argument("--repo", default=ROOT, type=Path, help="full clone for historical source reads")
    parser.add_argument("--base", default=os.environ.get("CI_BASE_SHA"), help="compare against this full commit SHA")
    args = parser.parse_args()
    upstream = ledger(LEDGER.read_text("utf8"))
    branch = ledger(BRANCH.read_text("utf8"))
    cases = upstream | branch
    if args.suite == "history":
        history(upstream, branch, args.repo, args.base)
    elif args.suite in ("go", "go-history", *RACE_CASES):
        with args.file.open("rb") if args.file else sys.stdin.buffer as lines:
            results = go_events(lines)
        if args.suite in RACE_CASES:
            verify_race(args.suite, results)
        elif args.suite == "go-history":
            verify_go_controls(upstream, results)
        else:
            verify(cases, "go", results)
    else:
        if not args.file:
            parser.error("report path required")
        read = vitest if args.suite == "web" else playwright
        verify(cases, args.suite, read(json.loads(args.file.read_text("utf8"))))


if __name__ == "__main__":
    try:
        main()
    except (KeyError, ValueError, OSError, subprocess.CalledProcessError) as error:
        sys.exit(f"Regression checks failed: {error}")
