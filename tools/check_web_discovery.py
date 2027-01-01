"""Compare independently collected test names with a validated run."""

from collections import Counter
from functools import cache
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]


def _name(value):
    if not isinstance(value, str) or not value.strip():
        raise ValueError("测试清单名称为空或格式无效")
    return value


def _vitest(listing, report):
    @cache
    def relative(file):
        return Path(_name(file)).resolve().relative_to(ROOT).as_posix()

    expected = [(relative(item["file"]), _name(item["name"])) for item in listing]
    actual, pairs = [], []
    for file in report["testResults"]:
        path = relative(file["name"])
        for test in file["assertionResults"]:
            # Vitest list joins suites with ' > ', whereas the run uses a
            # space. Splitting the list name would corrupt literal separators.
            if not isinstance(test["ancestorTitles"], list):
                raise ValueError("Vitest 测试分组无效")
            parts = [_name(s) for s in test["ancestorTitles"]] + [_name(test["title"])]
            actual.append((path, " > ".join(parts)))
            pairs.append((path, " ".join(parts)))
    return expected, actual, pairs


def _browser_cases(suites, *, listing, parents=()):
    for suite in suites:
        # test.describe(callback) is an anonymous nested suite in Playwright.
        title = suite["title"]
        group = parents + ("" if parents and title == "" else _name(title),)
        yield from _browser_cases(suite.get("suites", []), listing=listing, parents=group)
        for spec in suite["specs"]:
            path = "web/e2e/" + _name(spec["file"])
            if not spec["tests"]:
                raise ValueError("Playwright 测试项目为空")
            for test in spec["tests"]:
                # --list marks normally runnable cases skipped with no attempts.
                if listing and (test["status"] != "skipped" or test["results"] != []
                                or test["expectedStatus"] != "passed"):
                    raise ValueError("Playwright 发现清单中包含不可运行或已执行的测试")
                yield path, _name(spec["title"]), group, _name(spec["id"]), test["projectId"]


def _playwright(listing, report):
    expected = list(_browser_cases(listing["suites"], listing=True))
    stats = listing["stats"]
    if (listing["errors"] != [] or stats["skipped"] != len(expected)
            or any(stats[key] for key in ("expected", "flaky", "unexpected"))):
        raise ValueError("Playwright 发现清单有错误或数量不一致")
    actual = list(_browser_cases(report["suites"], listing=False))
    return expected, actual, [item[:2] for item in actual]


def verify_discovery(suite, discovered_json, reported_pairs, report_json):
    """Require the exact same test identities, regardless of execution order."""
    try:
        collect = {"web": _vitest, "e2e": _playwright}[suite]
        expected, actual, pairs = collect(discovered_json, report_json)
        listed, executed = set(expected), set(actual)
        valid_pairs = Counter(pairs) == Counter(reported_pairs)
    except (AttributeError, KeyError, OSError, RecursionError, TypeError, ValueError):
        raise ValueError("前端测试发现清单或执行报告无效") from None
    if not valid_pairs or not listed or len(listed) != len(expected) or len(executed) != len(actual):
        raise ValueError(f"{suite} 发现清单为空、测试名重复或通过记录不一致")
    if listed != executed:
        raise ValueError(f"{suite} 缺少通过记录 {len(listed - executed)}，发现清单遗漏 {len(executed - listed)}")
    print(f"{suite} 已核对 {len(listed)} 个测试")
