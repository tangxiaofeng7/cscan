"""Check a privacy-filtered acceptance run against independent historical cases."""

import json
import os
from pathlib import Path
import re
import sys


HISTORY = Path(__file__).with_name("ci") / "acceptance-cases.tsv"


def baseline(contents=None):
    if contents is None:
        contents = HISTORY.read_text(encoding="utf-8")
    cases = {}
    for n, line in enumerate(contents.splitlines(), 1):
        source, case, status, ids = line.split("\t")
        key = f"{source}/{case}"
        if (key in cases or not re.fullmatch(r"[\w-]+/[\w.-]+", key)
                or status not in ("PASS", "FAIL")
                or not re.fullmatch(r"-|D-\d{3}(,D-\d{3})*", ids)):
            raise ValueError(f"验收历史第 {n} 行有误")
        cases[key] = (status, set() if ids == "-" else set(ids.split(",")))
    if not cases:
        raise ValueError("验收历史为空")
    return cases


def evaluate(cases, statuses):
    """Ignore the incoming defect labels: the test identity determines coverage."""
    missing = cases.keys() - statuses.keys()
    rejected = {key for key in cases.keys() & statuses.keys() if statuses[key] != "PASS"}
    affected = {bug for key in missing | rejected for bug in cases[key][1]}
    return missing, rejected, affected


def check(statuses):
    cases = baseline()
    missing, rejected, affected = evaluate(cases, statuses)
    other_failures = sum(value == "FAIL" for key, value in statuses.items() if key not in cases)
    print(f"验收回归 {len(cases)} 项，缺失 {len(missing)}，未通过 {len(rejected)}，"
          f"涉及历史缺陷 {len(affected)}，其他失败 {other_failures}")
    for key in sorted(missing | rejected):
        print(key, "缺失" if key in missing else "未通过", *sorted(cases[key][1]), file=sys.stderr)
    return int(bool(missing or rejected or other_failures))


def summary(revision, statuses):
    # Never export names of new cases, titles, evidence paths or raw results.
    if not re.fullmatch("[0-9a-f]{40}", revision):
        raise ValueError("invalid revision")
    cases = baseline()
    return json.dumps({
        "revision": revision,
        "results": [[key, statuses[key]] for key in cases if key in statuses],
        "otherFailures": sum(v == "FAIL" for k, v in statuses.items() if k not in cases),
    }, separators=(",", ":"))


def _unique_fields(pairs):
    result = dict(pairs)
    if len(result) != len(pairs):
        raise ValueError("duplicate summary field")
    return result


def verify_summary(raw, revision):
    data = json.loads(raw, object_pairs_hook=_unique_fields)
    if (not isinstance(data, dict) or set(data) != {"revision", "results", "otherFailures"}
            or not isinstance(data["results"], list)
            or not re.fullmatch("[0-9a-f]{40}", revision) or data["revision"] != revision
            or type(data["otherFailures"]) is not int or data["otherFailures"] != 0):
        raise ValueError("wrong revision or additional failures")
    statuses = {}
    cases = baseline()
    for row in data["results"]:
        if not isinstance(row, list) or len(row) != 2 or not isinstance(row[0], str):
            raise ValueError("invalid result row")
        key, status = row
        if key not in cases or key in statuses:
            raise ValueError("unknown or duplicate case")
        statuses[key] = status
    return check(statuses)


if __name__ == "__main__":
    try:
        sys.exit(verify_summary(os.environ["ACCEPTANCE_REPORT"], os.environ["GITHUB_SHA"]))
    except (KeyError, TypeError, ValueError, RecursionError):
        sys.exit("验收摘要无效、存在其他失败或提交号与本次构建不一致")
