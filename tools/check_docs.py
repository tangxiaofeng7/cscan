"""Check the local documentation references and examples without network access."""

import json
import re
import stat
import sys
from pathlib import Path
from urllib.parse import unquote, urlsplit


ROOT = Path(__file__).resolve().parents[1]
LINK = re.compile(r'\]\(([^)]+)\)|(?:src|srcset)="([^"]+)"')
TREE = re.compile(r"^((?:│   |    )*)[├└]── (.*)$")
EXAMPLE = re.compile(r"`([.\w/-]+\.(?:go|js|vue|json|ya?ml|md|sh|ps1)|handler/\w+)`")


def example_exists(name):
    if name.startswith("handler/"):
        return (ROOT / "api/internal" / name).exists()
    if name.startswith("components/"):
        return (ROOT / "web/src" / name).is_file()
    if name.endswith(".vue") and not name.startswith("web/"):
        return any((ROOT / "web/src" / folder / name).is_file()
                   for folder in ("views", "components/asset", "layouts"))
    if "/" not in name and name.endswith((".js", ".go")):
        return any((ROOT / folder / name).is_file() for folder in (
            "web/src/api", "web/src/stores", "api/internal/svc",
            "api/internal/logic", "internal/scheduler", "internal/scanner",
        ))
    return (ROOT / name).is_file()


def outside_fences(lines):
    """Blank out fenced blocks while preserving line numbers and block breaks."""
    fence = ""
    for line in lines:
        marker = re.match(r"^ {0,3}(`{3,}|~{3,})(.*)$", line)
        if marker:
            if not fence:
                fence = marker[1]
            elif marker[1].startswith(fence) and not marker[2].strip():
                fence = ""
        yield "" if marker or fence else line


def markdown_anchors(document):
    """Collect ATX headings outside code fences, including repeated headings."""
    anchors = set()
    for line in outside_fences(document.read_text(encoding="utf-8-sig").splitlines()):
        heading = re.match(r"^ {0,3}#{1,6}[ \t]+(.+)$", line)
        if not heading:
            continue
        title = re.sub(r"\s+#+\s*$", "", heading[1]).strip().lower()
        base = re.sub(r"[^\w -]", "", title).replace(" ", "-")
        slug = base
        suffix = 0
        while slug in anchors:
            suffix += 1
            slug = f"{base}-{suffix}"
        anchors.add(slug)
    return anchors


def table_overflows(lines):
    """GFM fills short rows but silently drops cells past the header width."""
    header = width = 0
    for number, line in enumerate(outside_fences(lines), 1):
        text = line.strip()
        if (not text or line.startswith(("    ", "\t"))
                or re.match(r"(?:#{1,6}(?:\s|$)|>|(?:[-+*]|\d+[.)])\s)", text)
                or re.fullmatch(r"(?:-\s*){3,}|(?:\*\s*){3,}|(?:_\s*){3,}", text)):
            header = width = 0
            continue
        # Even in inline code, a literal pipe needs a backslash. The two
        # optional edge delimiters do not introduce empty cells.
        cells = re.split(r"(?<!\\)\|", text)
        if not cells[0]:
            cells.pop(0)
        if cells and not cells[-1]:
            cells.pop()
        if width:
            if len(cells) > width:
                yield number, width, len(cells)
        elif (header and len(cells) == header and "|" in text
              and all(re.fullmatch(r":?-+:?", cell.strip()) for cell in cells)):
            width = header
        else:
            header = len(cells)


def local_target(document, path):
    """Walk the exact on-disk spelling without following links out of the tree."""
    if not path:
        return document
    current = document.parent
    for part in path.split("/"):
        if not part or part == ".":
            continue
        if part == "..":
            if current == ROOT:
                return None
            current = current.parent
            continue
        if ":" in part or not any(child.name == part for child in current.iterdir()):
            return None
        current /= part
        info = current.lstat()
        if stat.S_ISLNK(info.st_mode) or getattr(info, "st_file_attributes", 0) & stat.FILE_ATTRIBUTE_REPARSE_POINT:
            return None
    return current


def link_exists(document, raw, headings):
    try:
        url = urlsplit(raw.strip("<>"))
        # External and protocol-relative URLs must never become filesystem calls.
        if url.scheme or url.netloc:
            return True
        path = unquote(url.path, errors="strict").replace("\\", "/")
        if path.startswith("//"):
            return True
        if path.startswith("/") or "\x00" in path:
            return False
        target = local_target(document, path)
        if target is None:
            return False
        if url.fragment and target.suffix.lower() == ".md":
            if target not in headings:
                headings[target] = markdown_anchors(target)
            return unquote(url.fragment, errors="strict") in headings[target]
        return True
    except (OSError, ValueError):
        return False


def check_document(document):
    headings = {}
    lines = document.read_text(encoding="utf8").splitlines()
    for number, width, actual in table_overflows(lines):
        yield f"{document.name}:{number} 表格有 {actual} 列，超过表头的 {width} 列，多余内容不会显示"
    stack = [ROOT]
    for number, line in enumerate(lines, 1):
        location = f"{document.name}:{number}"
        for link, image in LINK.findall(line):
            if not link_exists(document, link or image, headings):
                yield f"{location} 链接失效 {link or image}"
        if document.name != "CLAUDE.md":
            continue
        tree = TREE.match(line)
        if tree:
            depth = len(tree[1]) // 4
            stack = stack[:depth + 1]
            parent = stack[-1]
            names = tree[2].split("#")[0].split()
            for token in names:
                name = token.split("（")[0]
                if name != "/" and not any(parent.glob(name)):
                    yield f"{location} 目录树路径失效 {(parent / name).relative_to(ROOT)}"
            stack.append(parent / names[0])
        for name in EXAMPLE.findall(line):
            if not example_exists(name):
                yield f"{location} 示例路径失效 {name}"
        for name in re.findall(r"(?:^|\s|')((?:\./)?src/tests/[\w.-]+\.js)", line):
            if not (ROOT / "web" / name).is_file():
                yield f"{location} 前端测试路径失效 {name}"


def unique_object(pairs):
    obj = {}
    for key, value in pairs:
        if key in obj:
            raise ValueError(f"重复翻译键 {key!r}")
        obj[key] = value
    return obj


def message_parameters(obj, path=()):
    if isinstance(obj, dict):
        for key, value in obj.items():
            yield from message_parameters(value, (*path, key))
    elif isinstance(obj, str):
        # Vue i18n supports named and positional parameters. Literal
        # interpolations such as {'@'} are not arguments to the message.
        yield path, set(re.findall(r"\{\s*([a-zA-Z_][\w$-]*|\d+)\s*\}", obj))
    else:
        raise ValueError(f"翻译 {'.'.join(path)} 必须是字符串")


def check_locales(directory):
    keys = {}
    for locale in ("zh-CN", "en-US"):
        file = directory / f"{locale}.json"
        try:
            messages = json.loads(file.read_text(encoding="utf8"), object_pairs_hook=unique_object)
            if not isinstance(messages, dict) or not messages:
                raise ValueError("语言包必须是非空对象")
            keys[locale] = dict(message_parameters(messages))
            worker = messages.get("worker", {})
            if isinstance(worker, dict):
                for key, value in worker.items():
                    if (isinstance(value, str) and re.search(r"日志|\blogs?\b", value, re.I)
                            and re.search(r"WebSocket|推送|重新连接|\breconnect\b", value, re.I)):
                        yield f"{locale} 保留了旧版实时日志文案 worker.{key}"
        except (OSError, ValueError) as exc:
            yield f"{file.name} {exc}"
    if len(keys) == 2:
        for lang, other in (("zh-CN", "en-US"), ("en-US", "zh-CN")):
            for key in sorted(keys[other].keys() - keys[lang].keys()):
                yield f"{lang} 缺少翻译 {'.'.join(key)}"
        for key in sorted(keys["zh-CN"].keys() & keys["en-US"].keys()):
            if keys["zh-CN"][key] != keys["en-US"][key]:
                yield f"中英文翻译参数不同 {'.'.join(key)}"


def check_log_guide(guide):
    """Cross-check advertised message names against both ends of the connection."""
    declared = set()
    for line in guide.splitlines():
        if "Worker 通信" in line or "WebSocket" in line:
            for group in re.findall(r"\b([A-Z][A-Z_]*(?:/[A-Z][A-Z_]*)+)\s*消息", line):
                declared.update(group.split("/"))
            declared.update(re.findall(r"\bLOG(?:_[A-Z]+)*\b", line))
    if not declared:
        yield "开发指南缺少 Worker 消息列表"
    for file in ("worker/internal/worker/wsclient.go", "api/internal/handler/worker/wshandler.go"):
        source = (ROOT / file).read_text(encoding="utf8")
        implemented = set(re.findall(r'^\s*WSType\w+\s*=\s*"([A-Z_]+)"', source, re.M))
        if declared - implemented:
            yield f"开发指南中的消息不在 {file} 中 {sorted(declared - implemented)}"
    reader = (ROOT / "api/internal/svc/worker_log_writer.go").read_text(encoding="utf8")
    for name in set(re.findall(r"\bWorkerLog(?:Reader|Writer)\b", guide)):
        if not re.search(rf"\btype\s+{name}\b", reader):
            yield f"开发指南引用不存在的日志类型 {name}"
    for line in guide.splitlines():
        if "WorkerLogs.vue" in line and re.search(r"实时日志|日志流|自动刷新", line):
            yield "WorkerLogs.vue 展示手动刷新的容器历史记录"


def main():
    issues = list(check_locales(ROOT / "web/src/i18n/locales"))
    issues.extend(check_log_guide((ROOT / "CLAUDE.md").read_text(encoding="utf8")))
    for file in ("CLAUDE.md", "README.md", "README_EN.md", "tools/README.md",
                 "ci/README.md", "tools/ci/README.md", "docs/artex-integration-plan.md"):
        issues.extend(check_document(ROOT / file))
    guide = (ROOT / "docs/artex-integration-plan.md").read_text(encoding="utf8")
    version = (ROOT / "VERSION").read_text(encoding="utf8").strip()
    labels = json.loads((ROOT / "web/src/i18n/locales/zh-CN.json").read_text(encoding="utf8"))
    for expected in (version, labels["navigation"]["assetManagement"], "`business_task_id`", "`taskId`"):
        if not expected or expected not in guide:
            issues.append(f"请核对 MCP 文档的适用版本、菜单和任务关联字段 {expected}")
    with (ROOT / "rules/fingerprint/custom-fingerprints.yml").open(encoding="utf8") as stream:
        custom = sum(line.startswith("- name:") for line in stream)
    for file in ("README.md", "README_EN.md"):
        text = (ROOT / file).read_text(encoding="utf8")
        counts = re.search(r"^- \*\*([\d,]+) (?:条指纹|fingerprints)\*\*.*?([\d,]+) [个 ]*Wappalyzer.*?([\d,]+) ", text, re.M)
        if counts:
            total, apps, rules = (int(n.replace(",", "")) for n in counts.groups())
            if rules == custom and total == apps + rules and f"-{total}-orange" in text:
                continue
        issues.append(f"{file} 请核对指纹数量和徽章，当前自定义规则 {custom:,} 条")
    for issue in issues:
        print(issue, file=sys.stderr)
    print(f"文档校验异常 {len(issues)}")
    return int(bool(issues))


if __name__ == "__main__":
    sys.exit(main())
