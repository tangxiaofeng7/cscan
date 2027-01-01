"""Check Staticcheck JSON, including warnings that need narrow exceptions."""

import hashlib
import json
import re
import sys
from collections import Counter
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]
# Pin only the bytes highlighted by Staticcheck. Unrelated edits and line
# moves are harmless. Another copy in the same file is a new diagnostic.
EXISTING = Counter({
    ("SA1019", "internal/scanner/brute/smb.go", "92c6a5ffc63d0124b3b4"): 1,
    ("SA9003", "internal/scanner/brute/mongodb.go", "2da6767b367d8a0daae0"): 2,
    ("SA4006", "internal/scanner/brute/smb.go", "a426a4e5cf997a7379d3"): 1,
    ("SA6005", "internal/scanner/nuclei.go", "2cfe295472a74e24af37"): 1,
})
# go-zero consumes these options itself. Do not ignore the whole SA5008
# family or allow misspelled fields and unrelated options in the same tag.
ZERO_TAG = re.compile(
    rb'`json:"[A-Za-z0-9_-]*,(?:optional|default=[0-9]+)"'
    rb'(?: form:"[A-Za-z0-9_-]+,(?:optional|default=[0-9]+)"| bson:"[A-Za-z0-9_-]+")?`'
)


def go_zero_tag(name, span):
    # InventoryRegistration is embedded in go-zero request types. Other
    # packages still get SA5008 for options unknown to encoding/json.
    request = name.startswith(("api/internal/types/", "api/internal/config/", "api/internal/handler/"))
    return (request or name == "internal/model/inventory_registration.go") and ZERO_TAG.fullmatch(span)


def check(lines, root=ROOT, existing=EXISTING):
    remaining = existing.copy()
    sources = {}
    problems = []
    for line in lines:
        item = json.loads(line)
        start, end = item["location"], item["end"]
        code, number = item["code"], start["line"]
        path = (root / start["file"]).resolve()
        name = path.relative_to(root).as_posix()
        position = f"{name}:{number}:{start['column']} {code}"
        if (item["severity"] != "warning" or start["file"] != end["file"]
                or number != end["line"] or number < 1 or path.suffix != ".go"):
            problems.append(position)
            continue
        if path not in sources:
            # Staticcheck columns are 1-based byte offsets, even after
            # non-ASCII identifiers or comments. The end is exclusive.
            sources[path] = path.read_bytes().split(b"\n")
        source = sources[path][number - 1].removesuffix(b"\r")
        left, right = start["column"] - 1, end["column"] - 1
        if not 0 <= left < right <= len(source):
            raise ValueError(f"invalid diagnostic span at {position}")
        span = source[left:right]
        if code == "SA5008" and go_zero_tag(name, span):
            continue
        key = code, name, hashlib.sha256(span).hexdigest()[:20]
        if remaining[key] <= 0:
            problems.append(position)
        else:
            remaining[key] -= 1
    for (code, name, digest), count in remaining.items():
        if count:
            problems.append(f"remove {count} obsolete exception(s) for {code} in {name} ({digest})")
    if problems:
        raise ValueError("\n".join(problems))


if __name__ == "__main__":
    try:
        check(sys.stdin.buffer)
    except (OSError, IndexError, KeyError, TypeError, ValueError) as error:
        sys.exit(f"Staticcheck failed: {error}")
