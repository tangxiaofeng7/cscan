"""Detect restored blocks from old fixes, without checking out or running old code.

Compare changed blocks of production files, independent of the current paths
and line numbers. This catches copies and backouts, not equivalent rewrites.
"""

import re
import subprocess
from collections import Counter, defaultdict
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]
# Do not learn exceptions from the PR being checked.
BASELINE = "f50ecad6de0ec9eeac03006be3e912976147a35c"
# These repairs covered several symptoms. Their direct tests address only
# part of the change. Retain the rollback check without counting it twice.
SUPPLEMENTAL = {
    "24badcb": ("worker/internal/worker/worker.go",),
    "aed832a": ("worker/resultqueue.go", "worker/worker.go"),
    "c7253b1": ("worker/logwriter.go", "worker/worker.go"),
    "810c925": ("scheduler/task_recovery.go",),
    "2b6cb3c": ("scheduler/scheduler.go",),
    "4027f58": ("worker/internal/worker/logwriter.go", "worker/internal/worker/worker.go"),
    "4c2648f": ("scanner/pipeline.go",),
    "091b059": ("scanner/masscan.go",),
    "f99bfa5": ("worker/task_runner_integration.go",),
    "2985f64": ("rpc/task/internal/logic/updatetasklogic.go",),
    "8e6bc79": ("worker/internal/worker/worker.go",),
    "b68b558": ("worker/logwriter.go",),
    "797efe6": ("rpc/task/internal/logic/updatetasklogic.go",),
    "eac04d1": ("internal/scheduler/task_recovery.go",),
    "598b0a7": ("scheduler/task_recovery.go",),
    "4b3d06c": ("internal/scheduler/scheduler.go",),
    "f96ebe8": ("api/internal/logic/vullogic.go",),
    "0a88b8c": ("internal/scanner/fingerprint.go",),
    "bd54e99": ("rpc/task/internal/logic/savevulresultlogic.go",),
    "9b368a0": ("worker/worker.go", "scanner/fingerprint.go"),
    "3625436": ("rpc/task/internal/logic/savetaskresultlogic.go",),
    "07fed39": ("worker/worker.go",),
}
# Some fixes also moved packages or redesigned unrelated pages. Select
# evidence from the affected files in the *old* tree only. At review time
# a copy can reappear under any filename, including a different package.
HISTORICAL_FILES = {
    **SUPPLEMENTAL,
    "3ec0a5c": ("internal/scanner/cmd_executor.go", "internal/scanner/masscan.go"),
    "34d2a9f": ("internal/scanner/httpx_cli.go", "internal/scanner/fingerprint.go"),
    "aa2389e": ("internal/scanner/nuclei.go",),
    "cd76b9f": ("internal/scanner/customfinger.go",),
    "b268e86": ("scanner/nmap.go", "scanner/target.go"),
    "7bb79d3": ("api/internal/logic/common/task_builder.go", "api/internal/logic/task_recovery_util.go"),
    "86539cb": ("api/internal/logic/taskquickcreatelogic.go",),
    "81a791e": ("internal/scanner/fingerprint.go", "worker/internal/worker/worker.go"),
    "496fc2d": ("internal/scheduler/reverify_exposure.go",),
    "6bbcfbe": ("internal/scanner/subdomain_bruteforce.go",),
    "63b29f2": ("api/internal/handler/worker/subtaskhandler.go", "rpc/task/internal/logic/incrsubtaskdonelogic.go"),
    "c65dbc2": ("api/internal/logic/poclogic.go",),
    "642c3f2": ("scanner/fingerprint.go",),
    "fa31d7d": ("api/internal/logic/common/task_builder.go",),
    "5d2dce8": ("scanner/nmap.go",),
    "8768bea": ("scanner/httpx_lib.go",),
    "e0a68b6": ("worker/worker.go",),
    "f06c1e9": ("scanner/nuclei.go",),
    "6cb6b3e": ("scanner/nuclei.go",),
    "3a5de71": ("scanner/fingerprint.go",),
    "16c43eb": ("cscan.sh",),
    "5a0e6a5": ("cscan.bat",),
    "136c5fa": ("worker/worker.go",),
    "665ee61": ("api/internal/logic/common/task_builder.go",),
    "dae4029": ("worker/internal/worker/httpclient.go",),
}
# Parent-side locations in the immutable historical blobs above. Select
# only the reviewed hunk of a mixed change. No line numbers or paths are
# imposed on today's files, and every retained block still needs a red/green
# contrast against both complete trees.
PARENT_HUNKS = {
    "c65dbc2": 1308, "642c3f2": 247, "fa31d7d": 314, "5d2dce8": 336,
    "8768bea": 144, "e0a68b6": 1304, "f99bfa5": 147, "f06c1e9": 403,
    "07fed39": 907, "6cb6b3e": 242, "b68b558": 66, "bd54e99": 209,
    "496fc2d": 91, "6bbcfbe": 917, "3a5de71": 199,
    "136c5fa": 594, "665ee61": 315,
}
LEXEME = re.compile(
    r"""(?P<comment>//[^\n]*|/\*[\s\S]*?\*/|<!--[\s\S]*?-->)"""
    r"""|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|`(?:\\.|[^`\\])*`"""
    r"""|\w+|:=|==|!=|&&|\|\||=>|<=|>=|\S"""
)


def tokens(text):
    # Keep literal contents and token boundaries (a b != ab). Discard layout
    # and comments between tokens so moving or reformatting a block is safe.
    return "\0" + "\0".join(m[0] for m in LEXEME.finditer(text) if not m.lastgroup) + "\0"


def git(repo, *args, data=None):
    return subprocess.run(["git", "-C", str(repo), *args], input=data,
                          stdout=subprocess.PIPE, check=True).stdout


def blobs(repo, names):
    """Read selected historical blobs in one subprocess, never via a shell."""
    data = git(repo, "cat-file", "--batch", data="".join(n + "\n" for n in names).encode())
    pos = 0
    for name in names:
        end = data.index(b"\n", pos)
        info = data[pos:end].split()
        if len(info) != 3 or info[1] != b"blob":
            raise ValueError(f"missing {name} (use a full Git history)")
        pos = end + 1
        size = int(info[2])
        yield data[pos:pos + size].decode("utf8")
        pos += size + 1


EXTENSIONS = (".go", ".vue", ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".css", ".scss", ".bat", ".cmd", ".sh")
SOURCES = tuple("*" + ext for ext in EXTENSIONS) + (
    ":!*_test.go", ":!*.pb.go", ":!*.test.*", ":!*.spec.*", ":!**/tests/**")


def changes(repo, commits, context):
    diff = git(repo, "show", "--format=commit %H", "--no-ext-diff", "--no-textconv",
               "--no-renames", "--diff-filter=M", "--full-index", "--no-color",
               "--src-prefix=a/", "--dst-prefix=b/",
               "--diff-algorithm=myers", f"-U{context}", *commits, "--", *SOURCES)
    for section in re.split(rb"(?m)^commit ", diff)[1:]:
        commit = section.split(b"\n", 1)[0].strip().decode()
        paths = HISTORICAL_FILES.get(commit[:7])
        for file in re.split(rb"(?m)^diff --git ", section)[1:]:
            if paths and not any(file.startswith(f"a/{p} b/{p}\n".encode()) for p in paths):
                continue
            pair = re.search(rb"(?m)^index ([0-9a-f]+)\.\.([0-9a-f]+)", file)
            ranges = re.findall(rb"(?m)^@@ -(\d+)(?:,(\d+))? \+", file)
            if point := PARENT_HUNKS.get(commit[:7]):
                ranges = [(start, count) for start, count in ranges
                          if int(start) <= point < int(start) + max(1, int(count or 1))]
            if pair and ranges:
                yield commit, pair[1].decode(), pair[2].decode(), ranges


def old_blocks(before, after, ranges):
    lines = before.splitlines(keepends=True)
    old, fixed = tokens(before), tokens(after)
    for start, count in ranges:
        offset = int(start) - 1
        block = tokens("".join(lines[offset:offset + int(count or 1)]))
        # Short or repetitive fragments are often unrelated boilerplate.
        if block.count("\0") < 25 or len(set(re.findall(r"\w+", block))) < 6:
            continue
        if block in old and block not in fixed:
            yield block


RESERVED = frozenset("""
break case chan const continue default defer else fallthrough for func go goto if
import interface map package range return select struct switch type var true false nil iota
""".split())


class LocalNames:
    """An additional match for a long Go block with renamed local bindings.

    Only allow a one-to-one substitution at repeated, unqualified names
    introduced by a short declaration in this block. Keep selectors, calls,
    labels, operators and literals exact. This is deliberately narrower than
    replacing every identifier, which can hide a fix to a field or API call.
    """

    @staticmethod
    def variable(word):
        return word.isidentifier() and word[0].islower() and word not in RESERVED

    @classmethod
    def pattern(cls, block):
        if ":=" not in block or block.count("\0") < 41:
            return None
        words = block[1:-1].split("\0")
        declared = set()
        for i, word in enumerate(words):
            if word != ":=":
                continue
            j = i - 1
            while j >= 0:
                if cls.variable(words[j]):
                    declared.add(words[j])
                if j < 2 or words[j-1] != ",":
                    break
                j -= 2
        indices = [i for i, w in enumerate(words) if w in declared
                   and (not i or words[i-1] != ".")
                   and (i+1 == len(words) or words[i+1] not in ("(", ":"))]
        counts = Counter(words[i] for i in indices)
        slots = [i for i in indices if counts[words[i]] > 1]
        if not slots:
            return None
        # Anchor the search in an unchanged run. Avoid a wildcard scan of
        # every possible start in every historical file.
        spans = zip([-1, *slots], [*slots, len(words)])
        left, right = max(spans, key=lambda span: span[1] - span[0])
        anchor = "\0" + "\0".join(words[left+1:right]) + "\0"
        if len(anchor) < 32 or right - left < 9:
            return None
        return cls(words, slots, anchor, left + 1)

    def __init__(self, words, slots, anchor, offset):
        self.words = words
        self.slots = set(slots)
        self.fixed = {word for i, word in enumerate(words) if i not in self.slots}
        self.anchor = anchor
        self.offset = offset

    def matches(self, words, anchor_index):
        start = anchor_index - self.offset
        if start < 0 or start + len(self.words) > len(words):
            return False
        bindings = {}
        for i, original in enumerate(self.words):
            current = words[start + i]
            if i not in self.slots:
                if current != original:
                    return False
            elif bindings.setdefault(original, current) != current:
                return False
            elif current != original and (current in self.fixed or not self.variable(current)):
                return False
        return len(set(bindings.values())) == len(bindings)


def occurrences(rules, sources):
    # A prefix is only a lookup key. Require the complete token sequence.
    index = defaultdict(set)
    for _, blocks in rules:
        for block in blocks:
            anchor = block.anchor if isinstance(block, LocalNames) else block
            index[anchor[:32]].add((anchor, block))
    found = defaultdict(set)
    for path, text in sources:
        source = tokens(text)
        words = None
        for n, token in enumerate(re.finditer("\0", source)):
            i = token.start()
            for anchor, block in index.get(source[i:i+32], ()):
                if not source.startswith(anchor, i):
                    continue
                if isinstance(block, LocalNames):
                    if words is None:
                        words = source[1:-1].split("\0")
                    if not block.matches(words, n):
                        continue
                found[block].add(path)
    return found


def tree(repo, revision):
    result = set()
    for line in git(repo, "ls-tree", "-rz", revision).split(b"\0"):
        if not line:
            continue
        meta, path = line.decode().split("\t", 1)
        mode, kind, oid = meta.split()
        if (kind == "blob" and mode != "120000" and path.endswith(EXTENSIONS)
                and not path.endswith(("_test.go", ".pb.go"))
                and not re.search(r"(^|/)tests/|\.(test|spec)\.", path)):
            result.add(oid)
    return result


def signatures(repo, commits):
    # Compact contexts still match when nearby code changes. Broader windows
    # disambiguate short edits that otherwise only touch common boilerplate.
    files = [entry for size in (0, 3, 8) for entry in changes(repo, commits, size)]
    ids = dict.fromkeys(oid for _, a, b, _ in files for oid in (a, b))
    sources = dict(zip(ids, blobs(repo, ids), strict=True))
    compiled = defaultdict(set)
    for commit, a, b, ranges in files:
        compiled[commit].update(old_blocks(sources[a], sources[b], ranges))
    # Verify each relaxed pattern independently. A similar block in a fixed
    # tree disqualifies only that pattern, not its stricter exact comparison.
    for blocks in compiled.values():
        blocks.update([p for block in blocks if (p := LocalNames.pattern(block))])

    # Recheck against the complete production trees, including renamed files
    # and sibling packages. A snippet still in use after the fix, or already
    # present elsewhere at the start of the audit, is ambiguous.
    revisions = list(dict.fromkeys([BASELINE, *commits, *(c + "^" for c in commits)]))
    with ThreadPoolExecutor(4) as pool:
        trees = dict(zip(revisions, pool.map(lambda rev: tree(repo, rev), revisions)))
    ids = sorted(set.union(*trees.values()))
    found = occurrences(compiled.items(), zip(ids, blobs(repo, ids), strict=True))
    for commit, blocks in compiled.items():
        usable = {block for block in blocks if found[block] & trees[commit + "^"]
                  and not found[block] & trees[commit] and not found[block] & trees[BASELINE]}
        if usable:
            yield commit, usable


def restored(rules, sources):
    found = occurrences(rules, sources)
    for commit, blocks in rules:
        hits = blocks & found.keys()
        if hits:
            yield commit, sorted(set.union(*(found[b] for b in hits)))


def check_moved_blocks(rules):
    """Challenge each retained matcher in isolation, without sibling rules."""
    renamed = set()
    for commit, blocks in rules:
        for block in blocks:
            if isinstance(block, LocalNames):
                names = {block.words[i] for i in block.slots}
                prefix = "movedLocal"
                while any(word.startswith(prefix) for word in block.words):
                    prefix += "X"
                bindings = {name: prefix + str(i) for i, name in enumerate(sorted(names))}
                text = " ".join(bindings[w] if i in block.slots else w
                                for i, w in enumerate(block.words))
                renamed.add(commit)
            else:
                text = block[1:-1].replace("\0", " ")
            sample = [("moved/file", "/* moved */\n" + text)]
            if not any(restored([(commit, {block})], sample)):
                raise ValueError(f"{commit}: failed moved-block control ({type(block).__name__})")
    return renamed


def current_sources():
    for raw in git(ROOT, "ls-files", "-z", "--cached", "--others", "--exclude-standard",
                   "--", *SOURCES).split(b"\0"):
        path = raw.decode("utf8")
        file = ROOT / path
        if file.is_file() and not file.is_symlink():
            yield path, file.read_text("utf8")


def check(repo, commits):
    if not commits:
        return set()
    rules = list(signatures(repo, commits))
    missing = set(commits) - {commit for commit, _ in rules}
    if missing:
        raise ValueError(f"missing historical controls {sorted(missing)} (use full history)")
    rename_controls = check_moved_blocks(rules)
    failures = [f"{paths} restore blocks removed in {commit[:7]}. Review ci/history.tsv"
                for commit, paths in restored(rules, current_sources())]
    if failures:
        raise ValueError("\n".join(failures))
    exact = sum(isinstance(block, str) for _, blocks in rules for block in blocks)
    renamed = sum(isinstance(block, LocalNames) for _, blocks in rules for block in blocks)
    print(f"Verified {exact} old blocks and {renamed} local rename patterns from {len(commits)} revision pairs.")
    return rename_controls
