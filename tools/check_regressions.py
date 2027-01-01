"""Cross-check the historical regression inventory against one real CI run."""

import argparse
import json
import os
import re
import subprocess
import sys
from pathlib import Path

if __package__:
    from . import acceptance_gate, check_go_results, check_web_discovery
else:
    import acceptance_gate
    import check_go_results
    import check_web_discovery


ROOT = Path(__file__).resolve().parents[1]
CATALOG = ROOT / "tools/ci"
REVIEW_BASELINE = CATALOG / "review-baseline.json"

# Several historical regressions affect just one row of a parameterized
# test. Matching a single surviving row would silently lose that protection.
def variant_limits(contents):
    def unique(pairs):
        limits = dict(pairs)
        if len(limits) != len(pairs):
            raise ValueError("参数化场景下限编号重复")
        return limits

    values = json.loads(contents, object_pairs_hook=unique)
    if not isinstance(values, dict) or not values or any(type(n) is not int or n < 2 for n in values.values()):
        raise ValueError("参数化场景下限必须为不小于 2 的整数")
    return values


MIN_VARIANTS = variant_limits((CATALOG / "variants.json").read_text(encoding="utf-8"))

GROUPS = {
    "local": ["go", "web"],
    "review": ["review"],
    "restoration": ["restoration"],
    "configuration": ["configuration"],
    "functions": ["current-functions"],
    "assessment": ["assessment"],
    "acceptance": ["acceptance1", "acceptance2"],
    "upstream": ["upstream"],
    "issues": ["issues"],
    "related": ["related"],
}

# A single cause may be cited by several sources. Within each source,
# sharing a test requires an explicit review of the distinct assertions.
SHARED = (
    # One page visit asserts both the number of requests and the state after
    # a nested error, recorded as separate observations in the baseline.
    *({"RS-nested-Inventory-" + tab, "RS-inventory-Inventory-" + tab}
      for tab in ("dir", "js", "sensitive", "vuln")),
    {"CV04", "CV08"},                    # one browser journey, separate filter and read-failure assertions
    {"D-003", "D-139"},                  # administrator-only settings endpoints
    {"D-146", "D-278"},                 # account fields and contact information
    {"D-158", "D-280"},                 # token form submit and name validation
    {"D-206", "D-207"},                 # stable rankings and absent ports
    {"D-219", "D-234"},                 # node order and read-only log volume
    {"D-062/privacy", "D-250/privacy"},  # task and generic error envelopes
    {"D-057", "D-263", "D-265"},        # numeric precision, translations and menu paths
    {"D-275", "D-276"},                 # organization name and status
    {"D-227", "D-308", "D-309"},        # documentation contracts
    {"d3cdb7b", "b45b829"},             # early theme and tooltip contrast
    {"8fdceba", "bedb62d", "d19339d", "1314bd3", "17d6f99"},  # locale keys
    {"8f5bc7c", "25cde75"},             # frontend release metadata
    {"2b6cb3c", "810c925"},             # discarded JSON errors on different storage paths
    {"c349a60", "9c9a3a3", "f0b50ea"},  # ESLint
    {"73987de", "24badcb", "aa2389e", "9ae3f53", "6538d1c", "20a9c2e", "69a4bd8"},  # gofmt
    {"1b7b962", "3f8b547", "4d08fcb", "0e439e8", "2a1d664", "aed832a"},  # go vet
)


def check_shared(bindings):
    owners = {}
    for key, signature in bindings:
        owners.setdefault(signature, set()).add(key)
    for keys in owners.values():
        if len(keys) > 1 and not any(keys <= allowed for allowed in SHARED):
            raise ValueError(f"同一来源重复绑定同一检查，需核实各自断言 {sorted(keys)}")


def source_cases(groups):
    # Additional assertions are not incidents. Check them for overlap with
    # their own source, without conflating incidents reported by two sources.
    for group, cases in groups.items():
        if group != "related":
            extra = {key: row for key, row in groups.get("related", {}).items() if key.partition("/")[0] in cases}
            yield {**cases, **extra}


def check_catalog_bindings(groups):
    for cases in source_cases(groups):
        check_shared((key, item) for key, item in cases.items() if item[0] != "-")


def compare_catalog(groups, previous):
    """A new mapping must not offset a dropped case from a different incident."""
    check_catalog_bindings(groups)
    if "variants" in previous:
        for key, minimum in variant_limits(previous["variants"]).items():
            if MIN_VARIANTS.get(key, 1) < minimum:
                raise ValueError(f"参数化场景下限降低 {key}")
    if "acceptance-cases" in previous:
        current = acceptance_gate.baseline()
        original = acceptance_gate.baseline(previous["acceptance-cases"])
        if current != original:
            raise ValueError("历史批次的用例、状态或缺陷关联发生变化，请为新批次单独保存记录")
    for group, names in GROUPS.items():
        for name in names:
            for line in previous.get(name, "").splitlines():
                key, _, suite, location, title = line.split("\t")
                if key not in groups[group] or (suite != "-" and groups[group][key][0] == "-"):
                    raise ValueError(f"{group} 删除了已有故障或保护 {key}")
                current = groups[group][key]
                if current[0] == "static" and suite != "-" and current != (suite, location, title):
                    raise ValueError(f"{group} 不得直接用其他静态规则替换已有保护 {key}")


def parent_catalog():
    # PR checkout is the merge commit. Read blobs only, never execute base code.
    def git(*args):
        return subprocess.check_output(["git", *args], cwd=ROOT, encoding="utf-8")

    # For a multi-commit push, HEAD^1 may already contain a weakened ledger.
    base = os.environ.get("CI_BASE_SHA")
    if not base or base == "0" * 40:
        base = "HEAD^1"
    elif not re.fullmatch("[0-9a-f]{40}", base):
        raise ValueError("CI_BASE_SHA 必须是完整提交号")
    paths = set(git("ls-tree", "-r", "--name-only", base, "--", "tools/ci").splitlines())
    catalogs = [name for names in GROUPS.values() for name in names] + ["acceptance-cases"]
    previous = {name: git("show", base + ":tools/ci/" + name + ".tsv")
                for name in catalogs if f"tools/ci/{name}.tsv" in paths}
    if "tools/ci/variants.json" in paths:
        previous["variants"] = git("show", base + ":tools/ci/variants.json")
    return previous


def restoration_ids(source):
    ids = [f"RS-{group}-{item['name']}" for group in ("nested", "providers", "inventory")
           for item in source[group]]
    ids.extend(f"RS-layout-{item['name']}-{item['width']}" for item in source["layout"]["cases"])
    # Two fetches during the same initial render constitute one incident.
    if source["version"]:
        ids.append("RS-version")
    if len(ids) < 28 or len(ids) != len(set(ids)):
        raise ValueError("恢复评审场景缺失或重复")
    return set(ids)


def configuration_ids(source):
    ids = [f"CF-{item['name']}-{item['width']}" for item in source["first"]]
    for line in source["observed"]:
        if line.startswith("=== RUN"):
            match = re.fullmatch(r"=== RUN\s+TestManagedSettingsMongo/(\w+)/(\w+)", line)
            if not match:
                raise ValueError("配置评审测试名无法识别")
            ids.append(f"CF-{match[1]}-{match[2]}")
    if len(ids) < 10 or len(ids) != len(set(ids)):
        raise ValueError("配置评审场景缺失或重复")
    return set(ids)


def inventory():
    seen = set()
    cases = {}
    for group, files in GROUPS.items():
        entries = {}
        for name in files:
            path = CATALOG / (name + ".tsv")
            for n, line in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
                fields = line.split("\t")
                if len(fields) != 5 or not all(x.strip() for x in fields):
                    raise ValueError(f"{path.name}:{n} 需要五列")
                key, _, suite, location, title = fields
                if any(x != x.strip() for x in fields):
                    raise ValueError(f"{path.name}:{n} 字段两端含空白")
                if key in seen:
                    raise ValueError(f"{path.name}:{n} 重复编号 {key}")
                seen.add(key)
                if ".." in location.split("/") or "\\" in location or ":" in location or location.startswith("/"):
                    raise ValueError(f"{path.name}:{n} 用例路径必须位于仓库内")
                if suite == "-":
                    valid = (location, title) == ("-", "-")
                elif suite == "go":
                    valid = (re.fullmatch(r"Test\w+(?:/.+)?", title)
                             and location.split("/")[0] in ("api", "internal", "pkg", "worker", "tools")
                             and (ROOT / location).is_dir())
                elif suite in ("web", "e2e"):
                    prefix = "web/src/" if suite == "web" else "web/e2e/"
                    valid = location.startswith(prefix) and (ROOT / location).is_file()
                elif suite == "static":
                    valid = (location, title) in {
                        ("go", "vet"), ("go", "gofmt"), ("web", "lint"), ("windows", "launcher"),
                        ("web", "build"), ("web", "coverage"), ("repo", "docs"),
                        ("docker", "compose"), ("docker", "rotation"),
                        ("docker", "redirect"), ("docker", "toolchain"), ("docker", "nginx"), ("docker", "cgo"),
                    }
                else:
                    valid = False
                if not valid or (key in MIN_VARIANTS and suite not in ("web", "e2e")):
                    raise ValueError(f"{path.name}:{n} {key} 检查类型或位置无效")
                entries[key] = (suite, location, title)
        cases[group] = entries

    # Preserve the original denominators even in a shallow CI checkout.
    baseline = json.loads(REVIEW_BASELINE.read_text(encoding="utf-8"))
    ids = baseline["review"]
    if (len(ids) < 32 or len(ids) != len(set(ids)) or set(ids) != cases["review"].keys()
            or not all(re.fullmatch(r"[A-Z]\d\d[a-z]?", key) for key in ids)):
        raise ValueError("评审用例编号与历史基线不一致")
    if restoration_ids(baseline["restoration"]) != cases["restoration"].keys():
        raise ValueError("恢复评审场景与历史基线不一致")
    if configuration_ids(baseline["configuration"]) != cases["configuration"].keys():
        raise ValueError("配置评审场景与历史基线不一致")
    # These two original review notes are local-only. Keep their published
    # numbering even when CI runs in a fresh checkout without those notes.
    for group, prefix, count in (("functions", "CV", 12), ("assessment", "EA", 33)):
        if not {f"{prefix}{i:02d}" for i in range(1, count + 1)} <= cases[group].keys():
            raise ValueError(f"{group} 历史评审编号不完整")
    confirmed = {f"D-{n:03d}" for n in range(1, 312) if n not in (168, 307)}
    if not confirmed.issubset(cases["acceptance"]):
        raise ValueError("验收缺陷清单不完整")
    evidence_ids = set().union(*(ids for _, ids in acceptance_gate.baseline().values()))
    if not confirmed <= evidence_ids <= cases["acceptance"].keys():
        raise ValueError("历史验收用例中有遗漏或未登记的缺陷编号")
    if len(cases["issues"]) < 24 or not all(re.fullmatch(r"#[1-9]\d*", k) for k in cases["issues"]):
        raise ValueError("GitHub 问题清单不完整或编号错误")
    for group, minimum in (("local", 131), ("upstream", 178)):
        if len(cases[group]) < minimum or not all(re.fullmatch("[a-f0-9]{7,40}", k) for k in cases[group]):
            raise ValueError(f"{group} 历史提交清单不完整或提交号错误")
    if not MIN_VARIANTS.keys() <= seen:
        raise ValueError("缺少参数化回归用例")
    primary = seen - cases["related"].keys()
    for key, (suite, _, _) in cases["related"].items():
        parent, _, label = key.partition("/")
        if not label or parent not in primary or suite not in ("go", "web", "e2e"):
            raise ValueError(f"附加断言缺少对应历史编号或执行器 {key}")
    check_catalog_bindings(cases)
    return cases


def acceptance_mode(setting, has_report):
    if setting.lower() not in ("", "false", "true"):
        raise ValueError("CSCAN_REQUIRE_ACCEPTANCE 只支持 true、false 或留空")
    if has_report:
        return "已收到本次提交的摘要，结果见独立验收作业。"
    if setting.lower() == "true":
        raise ValueError("已要求独立验收，但缺少本次提交的验收摘要")
    return "本次构建未接入独立验收，自动测试和门禁自检不代表实际验收结果。"


def failure_coverage(entries, history):
    """A shared failure counts once, and only when every confirmed cause is mapped."""
    protected = {key for key, (suite, _, _) in entries.items() if suite != "-"}
    failures = [ids for status, ids in history.values() if status == "FAIL"]
    linked = [ids for ids in failures if ids]
    return sum(ids <= protected for ids in linked), len(linked), len(failures) - len(linked)


def check_floors(groups):
    # Candidate upstream reports include ambiguous symptoms and unconfirmed causes.
    for group in ("local", "review", "restoration", "configuration", "functions", "assessment", "acceptance"):
        entries = groups[group]
        minimum = 98 if group == "local" else 90
        if not entries or 100 * sum(row[0] != "-" for row in entries.values()) < minimum * len(entries):
            raise ValueError(f"{group} 检查映射低于 {minimum}% 下限")
    count, size, _ = failure_coverage(groups["acceptance"], acceptance_gate.baseline())
    if not size or 10 * count < 9 * size:
        raise ValueError(f"已关联确认缺陷的验收失败记录映射低于 90% 下限 {count}/{size}")


def summary(groups):
    """Report coverage of the catalog separately from evidence of actual failures."""
    print("## 历史故障与日常 CI 检查")
    print("各来源有交叉，不能相加。表中数量按代表性断言或规则统计，部分只覆盖一个触发条件。")
    print("\n| 历史来源 | 有检查 | 总数 | 映射比例 | 达到 98% 还差 |")
    print("| --- | ---: | ---: | ---: | ---: |")
    for group, label in (("local", "本地修复"), ("review", "管理台评审"), ("restoration", "故障恢复场景"),
                         ("configuration", "配置并发和首屏场景"),
                         ("functions", "功能验证"), ("assessment", "资产与风险管理评审"), ("acceptance", "验收缺陷"),
                         ("upstream", "上游修复候选"), ("issues", "上游问题候选")):
        cases = groups[group]
        count = sum(suite != "-" for suite, _, _ in cases.values())
        size = len(cases)
        gap = max(0, (98 * size + 99) // 100 - count)
        print(f"| {label} | {count} | {size} | {count / size:.1%} | {gap} |")
    history = acceptance_gate.baseline()
    failed = [ids for status, ids in history.values() if status == "FAIL"]
    count, size, unlinked = failure_coverage(groups["acceptance"], history)
    if size:
        print(f"\n已关联确认缺陷的验收失败记录中，{count}/{size}（{count / size:.1%}）的关联编号均有检查。"
              f"另有 {unlinked} 条失败未关联确认缺陷，只纳入独立验收。")
    single = {key for ids in failed if len(ids) == 1 for key in ids}
    shared = set().union(*failed) - single
    print(f"\n历史验收失败记录中，{len(single)} 个缺陷有单独记录，另有 {len(shared)} 个只有共享记录。")
    gaps = {key for key, row in groups["acceptance"].items() if row[0] == "-"}
    affected = sum(bool(ids & gaps) for ids in failed)
    if gaps:
        print(f"尚无日常检查的 {len(gaps)} 个验收缺陷关联 {affected} 条失败记录，"
              f"其中 {len(gaps & single)} 个缺陷有单独记录，{len(gaps & shared)} 个只有共享记录，"
              f"{len(gaps - single - shared)} 个没有历史失败记录。")
    print("这些记录需要独立验收方复测。映射数量不能证明本次构建通过了测试或旧版回放。")


def vitest(data):
    tests = []
    files = set()
    for file in data["testResults"]:
        if file["status"] != "passed" or not file["assertionResults"]:
            raise ValueError("Vitest 文件未通过")
        path = Path(file["name"]).resolve().relative_to(ROOT).as_posix()
        if path in files:
            raise ValueError(f"Vitest 文件重复 {path}")
        files.add(path)
        for case in file["assertionResults"]:
            # Vitest can retain failures from an earlier attempt on a passed row.
            if case["status"] != "passed" or case.get("failureMessages") != [] or not case["fullName"].strip():
                raise ValueError(f"Vitest 用例未一次通过或报告不完整 {path}")
            tests.append((path, case["fullName"]))
    if (not tests or data["success"] is not True or len(tests) != data["numTotalTests"]
            or len(tests) != data["numPassedTests"]
            or any(data[name] for name in ("numFailedTests", "numPendingTests", "numTodoTests",
                                          "numFailedTestSuites", "numPendingTestSuites"))):
        raise ValueError("Vitest 报告与用例数量不一致或没有通过记录")
    return tests


def playwright(data):
    def walk(suites):
        for suite in suites:
            yield from walk(suite.get("suites", []))
            for spec in suite["specs"]:
                for test in spec["tests"]:
                    results = test["results"]
                    if (test["expectedStatus"] != "passed" or test["status"] != "expected"
                            or len(results) != 1 or results[0]["status"] != "passed"
                            or type(results[0].get("retry")) is not int or results[0]["retry"] != 0
                            or results[0].get("errors") != []):
                        raise ValueError(f"Playwright 用例未一次通过 {spec['file']}")
                    yield "web/e2e/" + spec["file"], spec["title"]

    tests = list(walk(data["suites"]))
    stats = data["stats"]
    if (not tests or data["errors"] or len(tests) != stats["expected"]
            or any(stats[k] for k in ("unexpected", "skipped", "flaky"))):
        raise ValueError("Playwright 报告不完整或有未通过、重试或跳过的用例")
    return tests


def check_files(suite, tests, root=ROOT):
    # Independent discovery catches a narrowed runner filter even when the
    # missing file has not yet been associated with a historical incident.
    if suite == "web":
        directory = root / "web/src"
        pattern = re.compile(r"\.(test|spec)\.(js|mjs|ts|jsx|tsx)$")
    else:
        directory = root / "web/e2e"
        pattern = re.compile(r"(^|\.)(test|spec)\.[cm]?[jt]sx?$")
    expected = {file.relative_to(root).as_posix() for file in directory.rglob("*")
                if pattern.search(file.name) and "node_modules" not in file.parts and file.is_file()}
    actual = {path for path, _ in tests}
    if not expected or expected != actual:
        raise ValueError(f"{suite} 报告文件与测试目录不一致，缺少 {sorted(expected - actual)}，"
                         f"额外 {sorted(actual - expected)}")
    print(f"{suite} 完整测试文件 {len(expected)}")


def valid_statement(location):
    # Source maps may point into different template fragments. V8 also
    # represents a statement ending at end-of-line with a null column.
    if not isinstance(location, dict):
        return False
    for side in ("start", "end"):
        pos = location.get(side)
        if not isinstance(pos, dict) or type(pos.get("line")) is not int or pos["line"] < 1:
            return False
        if side == "end" and "column" in pos and pos["column"] is None:
            continue
        if type(pos.get("column")) is not int or pos["column"] < 0:
            return False
    return True


def check_coverage(data, root=ROOT):
    """A nonempty JSON file alone does not prove that V8 collected coverage."""
    if not isinstance(data, dict):
        raise ValueError("覆盖率报告必须是文件映射")
    source = (root / "web/src").resolve()
    hits = 0
    for name, row in data.items():
        path = Path(name).resolve()
        if not path.is_relative_to(source) or not path.is_file() or row["path"] != name:
            raise ValueError("覆盖率记录路径与项目源码不一致")
        counts, locations = row["s"], row["statementMap"]
        if (not isinstance(counts, dict) or not isinstance(locations, dict)
                or counts.keys() != locations.keys()
                or not all(valid_statement(loc) for loc in locations.values())
                or any(type(n) is not int or n < 0 for n in counts.values())):
            raise ValueError("覆盖率语句和计数不一致")
        if ("tests" not in path.relative_to(source).parts and ".test." not in path.name
                and ".spec." not in path.name and path.suffix in {".js", ".mjs", ".jsx", ".ts", ".tsx", ".vue"}):
            hits += sum(n > 0 for n in counts.values())
    if hits == 0:
        raise ValueError("覆盖率报告没有执行过的项目源码语句")
    print(f"前端源码命中 {hits} 条语句")


def verify(cases, suite, tests):
    missing = []
    bindings = []
    # Repeated names and multiple browser projects do not add new scenarios.
    tests = set(tests)
    for key, (runner, location, title) in cases.items():
        if runner != suite:
            continue
        if suite == "go":
            matches = int(("cscan/" + location, title) in tests)
        else:
            matched = [test for test in tests if test[0] == location and title in test[1]]
            matches = len(matched)
            # A narrower title can borrow just one row of a protected group.
            bindings.extend((key, test) for test in matched)
        required = MIN_VARIANTS.get(key, 1)
        if matches < required:
            missing.append(key)
            print(f"{key} 通过记录不足 {matches}/{required} {location} {title}", file=sys.stderr)
    check_shared(bindings)
    return missing


def verify_run(groups, suite, tests):
    missing = {key for cases in source_cases(groups) for key in verify(cases, suite, tests)}
    failed = bool(missing)
    for group, cases in groups.items():
        mapped = sum(s != "-" for s, _, _ in cases.values())
        expected = sum(s == suite for s, _, _ in cases.values())
        passed = expected - len(cases.keys() & missing)
        label = "附加断言" if group == "related" else f"{group} 已映射 {mapped}/{len(cases)}"
        print(f"{label}，本次 {suite} 匹配 {passed}/{expected}")
    return failed


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("suite", choices=("go", "web", "e2e", "compare", "summary"))
    parser.add_argument("report", type=Path, nargs="?")
    parser.add_argument("--packages", type=Path, help="同一构建标签下 go list 输出的完整包清单")
    parser.add_argument("--discovered", type=Path, help="Go、Vitest 或 Playwright 独立枚举的测试清单")
    parser.add_argument("--coverage", type=Path, help="同一次 Vitest 运行产生的 coverage-final.json")
    args = parser.parse_args()
    if args.coverage and args.suite != "web":
        parser.error("--coverage 仅适用于 web")
    if args.discovered and (args.suite not in ("go", "web", "e2e") or args.suite == "go" and not args.packages):
        parser.error("--discovered 仅用于测试报告，Go 还需要 --packages")
    groups = inventory()
    check_floors(groups)
    if args.suite == "summary":
        summary(groups)
        if "CSCAN_HAS_ACCEPTANCE" in os.environ:
            print("\n" + acceptance_mode(os.environ.get("CSCAN_REQUIRE_ACCEPTANCE", ""),
                                          os.environ["CSCAN_HAS_ACCEPTANCE"] == "true"))
        return 0
    if args.suite == "compare":
        compare_catalog(groups, parent_catalog())
        return 0
    if not args.report:
        parser.error("测试报告路径不能为空")
    if args.suite == "go":
        tests = set()
        packages = None
        if args.packages:
            packages = set(args.packages.read_text(encoding="utf-8-sig").splitlines())
            if not packages or not all(x.startswith("cscan/") for x in packages):
                raise ValueError("Go 包清单为空或无效")
        with args.report.open("rb") as stream:
            status = check_go_results.check(stream, passed=tests, expected_packages=packages)
            if status == 2:
                return status
        if args.discovered:
            with args.discovered.open("rb") as stream:
                check_go_results.verify_discovery(stream, packages, tests)
    else:
        status = 0
        with args.report.open(encoding="utf-8") as stream:
            data = json.load(stream)
            tests = (vitest if args.suite == "web" else playwright)(data)
        check_files(args.suite, tests)
        if args.discovered:
            with args.discovered.open(encoding="utf-8") as stream:
                check_web_discovery.verify_discovery(args.suite, json.load(stream), tests, data)
        if args.coverage:
            with args.coverage.open(encoding="utf-8") as stream:
                check_coverage(json.load(stream))
    return int(verify_run(groups, args.suite, tests) or bool(status))


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (OSError, KeyError, TypeError, ValueError, AttributeError) as error:
        print(f"无法核对回归结果 {error}", file=sys.stderr)
        sys.exit(2)
