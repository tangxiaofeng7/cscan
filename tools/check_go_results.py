"""核对一次 go test -count=1 -json 的结果，特别是两条 MongoDB 集成路径。"""

import argparse
import json
import re
import sys
import unicodedata
from collections import Counter


# 这两个用例分别依赖 CSCAN_TEST_MONGO_PORT 和 CSCAN_TEST_MONGO_URI。
MONGO_CASES = {
    ("cscan/api/internal/svc", "TestNewServiceContext_InvalidRedis_ReturnsError"),
    ("cscan/internal/model", "TestScanDiff_DeleteOlderThan"),
}
OPTIONAL_TESTS = {
    ("cscan/api/internal/logic", "TestMCPNativeJobsARTEXTLS"),
    ("cscan/api/internal/mcpbridge", "TestMCPInsightsARTEXCoreToolTLS"),
    ("cscan/api/internal/mcpbridge", "TestDockerARTEX"),
    ("cscan/internal/scanner", "TestToolsFollowEgress"),
    ("cscan/worker/internal/worker", "TestEgressKeepsTaskLifecycle"),
}


def top_level_test(name):
    # Go accepts Test itself. The first rune after Test cannot be lowercase.
    return (name.startswith("Test") and (len(name) == 4 or unicodedata.category(name[4]) != "Ll")
            and all(c == "_" or c.isalpha() or c.isdecimal() for c in name[4:]))


def verify_discovery(stream, expected_packages, passed):
    """Compare go test -list '^Test' -json with an independent execution."""
    active, finished, listed, nonempty = set(), set(), set(), set()
    for line, raw in enumerate(stream, 1):
        try:
            event = json.loads(raw)
        except (ValueError, RecursionError):
            event = None
        if not isinstance(event, dict) or event.get("Test") or event.get("FailedBuild"):
            raise ValueError(f"Go 测试清单第 {line} 行不是有效的包事件")
        action, package = event.get("Action"), event.get("Package")
        if action == "build-output":
            continue
        if not isinstance(package, str) or package not in expected_packages or package in finished:
            raise ValueError(f"Go 测试清单第 {line} 行的包未知或已结束")
        if action == "start" and package not in active:
            active.add(package)
        elif package not in active:
            raise ValueError(f"Go 测试清单第 {line} 行缺少包开始事件")
        elif action == "output" and isinstance(event.get("Output"), str):
            for name in event["Output"].splitlines():
                if top_level_test(name):
                    if (package, name) in listed:
                        raise ValueError(f"Go 测试清单第 {line} 行重复列出测试")
                    listed.add((package, name))
                    nonempty.add(package)
        elif action == "pass" or (action == "skip" and package not in nonempty):
            active.remove(package)
            finished.add(package)
        else:
            raise ValueError(f"Go 测试清单第 {line} 行存在失败、跳过或异常事件")

    if not expected_packages or finished != expected_packages:
        raise ValueError("Go 测试清单缺少完整的包运行记录")
    listed.difference_update(OPTIONAL_TESTS)
    executed = {(pkg, name) for pkg, name in passed if top_level_test(name)}
    executed.difference_update(OPTIONAL_TESTS)
    if listed != executed:
        raise ValueError(f"Go 顶层测试缺少通过记录 {len(listed - executed)}，清单遗漏 {len(executed - listed)}")
    print(f"已核对 Go 包 {len(finished)}，顶层测试 {len(listed)}")


def test_location(package, test):
    # Subtest names and raw output may contain request values. Only expose
    # project import paths and top-level Go identifiers in shared CI logs.
    path = package.split(" ", 1)[0]
    if not re.fullmatch(r"cscan(?:/[a-zA-Z0-9_-]+)+", path):
        return ""
    name = test.split("/", 1)[0]
    return f" {path} {name}" if re.fullmatch(r"Test\w+", name) else f" {path}"


def check(stream, *, passed=None, expected_packages=None):
    active = {}
    paused = set()
    started = set()
    tested = set()
    missing = MONGO_CASES.copy()
    counts = Counter()
    incomplete = False
    for line, raw in enumerate(stream, 1):
        try:
            event = json.loads(raw)
        except (ValueError, RecursionError):
            event = None
        if not isinstance(event, dict):
            print(f"第 {line} 行不是有效的 Go 测试事件", file=sys.stderr)
            return 2
        action = event.get("Action")
        package = event.get("Package") or event.get("ImportPath")
        test = event.get("Test", "")
        if not (isinstance(package, str) and package and isinstance(test, str) and isinstance(action, str)):
            print(f"第 {line} 行缺少有效的包名或事件字段", file=sys.stderr)
            return 2

        key = package, test
        if action in ("output", "build-output"):
            continue
        if action in ("pause", "cont", "attr", "artifacts"):
            if (not test or key not in active or
                    (action == "pause" and key in paused) or (action == "cont" and key not in paused)):
                print(f"第 {line} 行没有对应的运行中测试或暂停状态", file=sys.stderr)
                incomplete = True
            elif action == "pause":
                paused.add(key)
            elif action == "cont":
                paused.remove(key)
            continue
        if action in ("start", "run"):
            if key in started or (action == "start") != (not test) or (test and (package, "") not in active):
                print(f"第 {line} 行的测试开始事件与日志不符", file=sys.stderr)
                return 2
            if test:
                tested.add(package)
                # A single t.Run label can contain slashes. Only the root
                # is guaranteed to be a distinct ancestor in the stream.
                if "/" in test and (package, test.partition("/")[0]) not in active:
                    print(f"第 {line} 行子测试缺少正在运行的顶层测试", file=sys.stderr)
                    incomplete = True
            started.add(key)
            active[key] = line
            continue
        if action == "build-fail":
            print(f"第 {line} 行构建失败{test_location(package, test)}")
            incomplete = True
            continue
        if action not in ("pass", "fail", "skip"):
            print(f"第 {line} 行的事件类型不受支持", file=sys.stderr)
            return 2
        if key not in active or (package, "") not in active:
            print(f"第 {line} 行缺少对应的未结束测试或包", file=sys.stderr)
            incomplete = True
            continue
        if key in paused or (test and "/" not in test and
                             any(pkg == package and name.startswith(test + "/") for pkg, name in active)):
            print(f"第 {line} 行测试仍处于暂停状态或子测试尚未结束", file=sys.stderr)
            incomplete = True
        del active[key]
        if test and "/" not in test:
            counts[action] += 1
        # 没有测试文件的包也会发出 skip，但不会先运行任何测试。
        if action == "fail" or (action == "skip" and package in tested):
            kind = "子测试" if "/" in test else "顶层测试" if test else "包"
            print(f"第 {line} 行{kind} {action}{test_location(package, test)}")
            incomplete = True
        elif action == "pass":
            missing.discard(key)
            if passed is not None and test:
                passed.add(key)

    print(f"顶层测试通过 {counts['pass']}，失败 {counts['fail']}，跳过 {counts['skip']}")
    for line in active.values():
        print(f"第 {line} 行开始的包或测试未结束")
    for package, test in sorted(missing):
        print("缺少 MongoDB 通过记录", package, test)
    if expected_packages is not None:
        executed = {pkg for pkg, name in started if not name}
        for package in sorted(expected_packages - executed):
            print("缺少 Go 包运行记录" + test_location(package, ""))
            incomplete = True
        if executed - expected_packages:
            print("存在清单外的 Go 包运行记录")
            incomplete = True
    return int(bool(active or missing or incomplete))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--skip-pattern", action="store_true", help="输出离线 CI 排除的完整测试名正则")
    parser.add_argument("log", nargs="?", help="go test -json 输出文件，默认从标准输入读取")
    args = parser.parse_args()
    if args.skip_pattern:
        if args.log:
            parser.error("--skip-pattern 不能替代报告校验")
        print("^(" + "|".join(sorted(re.escape(name) for _, name in OPTIONAL_TESTS)) + ")$")
        sys.exit(0)
    try:
        if args.log:
            with open(args.log, "rb") as source:
                sys.exit(check(source))
        sys.exit(check(sys.stdin.buffer))
    except OSError:
        parser.error("无法读取 Go 测试日志")
