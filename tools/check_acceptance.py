"""Read-only validation of evidence/<source>/cases.csv in one acceptance run."""

import argparse
import csv
import hashlib
import io
import json
import re
import stat
import struct
import sys
import unicodedata
import zipfile
import zlib
from collections import Counter, defaultdict
from pathlib import Path, PureWindowsPath
from xml.parsers import expat

if __package__:
    from . import acceptance_gate
else:
    import acceptance_gate


REQUIRED = {"功能编号", "验收状态", "证据位置", "实际结果", "缺陷编号"}
HISTORICAL = REQUIRED | {"一级模块", "二级功能", "具体操作", "页面路径", "关联接口", "所需权限", "测试方式", "预期结果"}
STATUSES = {"PASS", "FAIL", "BLOCKED", "NOT_TESTED", "N/A"}
METHODS = {"静态代码检查", "单元测试", "集成测试", "Mock 浏览器测试", "真实本地前后端联调", "数据库核验", "实际文件内容核验"}
VAGUE = re.compile(r"(符合预期|正常|通过|ok|pass|一致)[。.]?", re.IGNORECASE)
CHUNK = 64 * 1024
MIB = 1024 * 1024
SIZE_LIMITS = {".png": 128 * MIB, ".xlsx": 8 * MIB, ".json": 4 * MIB, ".jsonl": 8 * MIB, ".csv": 8 * MIB}
IGNORABLE = str.maketrans("", "", "\ufeff\u200b\u2060\x00")
# Default-ignorable code points outside category Cf. Combining letters and
# accents in general are significant and must remain distinct in case IDs.
IGNORABLE_MARK = re.compile(
    r"[\u034f\u115f-\u1160\u17b4-\u17b5\u180b-\u180f\u2065\u3164"
    r"\ufe00-\ufe0f\uffa0\ufff0-\ufff8\U000e0000-\U000e0fff]"
)
CONTROL = re.compile(r"[\x00-\x1f\x7f-\x9f\u2028\u2029\ud800-\udfff]")
TEXT_FORMATS = {".txt", ".log", ".meta", ".out", ".stderr", ".md", ".jsonl", ".csv"}


def references(raw):
    for item in re.split(r"[;；\r\n]+", raw):
        if not item.strip():
            continue
        item = re.sub(r"\s*(?:（[^（）]*）|\([^()]*\))$", "", item.strip())
        anchor = re.search(r"#L(\d+)(?:-L?(\d+))?$", item)
        if anchor:
            item = item[:anchor.start()]
        else:
            # Legacy record indices can start at zero and need not be line numbers.
            item = re.sub(r"(?:#\d+(?:-L?\d+)?|:\d+)$", "", item)
        # Preserve an empty path left by a standalone annotation or line number.
        yield item.strip().replace("\\", "/"), anchor.groups() if anchor else None


def linked(path):
    info = path.lstat()
    return stat.S_ISLNK(info.st_mode) or bool(
        getattr(info, "st_file_attributes", 0) & stat.FILE_ATTRIBUTE_REPARSE_POINT
    )


def clean(value):
    """Ignore formatting marks in labels and fields, never in file paths."""
    value = (value or "").translate(IGNORABLE).strip()
    # A Braille blank alone is not evidence. Keep spacing inside real Braille text.
    return value if any(ch.isprintable() and not ch.isspace() and ch != "\u2800" and not IGNORABLE_MARK.match(ch)
                        for ch in value) else ""


def csv_key(value):
    """Use the same visible column label or case ID in both manifests."""
    visible = IGNORABLE_MARK.sub("", value or "")
    return clean("".join(ch for ch in visible if unicodedata.category(ch) != "Cf"))


def display_key(name):
    """Escape invisible characters for display only. Directory keys stay literal."""
    return "".join(ch if ch.isprintable() and not IGNORABLE_MARK.match(ch)
                   else ch.encode("unicode_escape").decode("ascii") for ch in name)


class ValidationError(ValueError):
    """A diagnostic written by this checker, without raw paths or input data."""


def diagnostic(exc):
    if isinstance(exc, ValidationError):
        return str(exc)
    if isinstance(exc, (UnicodeError, csv.Error)):
        return "清单编码或 CSV 格式无效"
    return "无法读取校验输入，请检查路径和权限"


def valid_text(text, suffix, line):
    """Use physical lines, including embedded newlines in quoted CSV fields."""
    if suffix == ".jsonl":
        count = 0
        for count, record in enumerate(text, 1):
            load_json(record)
        return count >= max(line, 1)
    visible = False
    if suffix == ".csv":
        rows = csv.reader(text, strict=True)
        for row in rows:
            if any("\x00" in cell for cell in row):
                return False
            visible = visible or any(clean(cell) for cell in row)
        return visible and rows.line_num >= line
    # Decode the whole file even if a requested line was already seen.
    lines = 0
    partial = False
    for chunk in iter(lambda: text.read(CHUNK), ""):
        if (line or suffix in TEXT_FORMATS) and "\x00" in chunk:
            return False
        visible = visible or bool(clean(chunk))
        lines += chunk.count("\n")
        partial = not chunk.endswith("\n")
    return visible and lines + int(partial) >= line


def check_text(stream, suffix, line):
    prefix = stream.peek(3)
    if prefix.startswith((b"\xff\xfe", b"\xfe\xff")):
        encodings = ("utf-16",)
    elif prefix.startswith(b"\xef\xbb\xbf"):
        encodings = ("utf-8-sig",)
    else:
        encodings = ("utf-8", "gb18030")
    for encoding in encodings:
        stream.seek(0)
        text = io.TextIOWrapper(stream, encoding=encoding, newline="" if suffix == ".csv" else None)
        try:
            return valid_text(text, suffix, line)
        except UnicodeDecodeError:
            continue
        finally:
            text.detach()
    # Unknown formats may be binary. Only explicit line references require text.
    return not line and suffix not in TEXT_FORMATS


def invalid_data(*_):
    raise ValueError("无效的结构化证据")


def distinct_fields(pairs):
    """A repeated decoded key would silently discard an earlier value."""
    fields = dict(pairs)
    if len(fields) != len(pairs):
        invalid_data()
    return fields


def load_json(data):
    value = json.loads(data, parse_constant=invalid_data, object_pairs_hook=distinct_fields)
    if "\\u" in data:
        # A valid escaped pair has already become a single Unicode character.
        # Check decoded keys and string values for any remaining lone surrogate.
        pending = [value]
        while pending:
            item = pending.pop()
            if isinstance(item, str):
                item.encode("utf-8")
            elif isinstance(item, dict):
                pending.extend(item)
                pending.extend(item.values())
            elif isinstance(item, list):
                pending.extend(item)
    return value


def valid_json(data, line=0):
    # Decode the entire file once. Byte-wise splitting can break UTF-16/32
    # code units and would allow a new encoding on every event line.
    text = data.decode(json.detect_encoding(data))
    try:
        load_json(text)
    except json.JSONDecodeError:
        # go test -json emits one event per line even in .json attachments.
        actions = {"start", "run", "pause", "cont", "pass", "bench", "fail", "output", "skip"}
        count = 0
        for count, record in enumerate(io.StringIO(text, newline=None), 1):
            event = load_json(record)
            if (not isinstance(event, dict)
                    or not all(isinstance(event.get(k), str) and clean(event[k]) and not CONTROL.search(event[k])
                               for k in ("Time", "Action", "Package"))
                    or event["Action"] not in actions):
                return False
        return count >= max(2, line)
    # Count physical CR/LF/CRLF lines only, not Unicode separators in strings.
    return not line or sum(1 for _ in io.StringIO(text, newline=None)) >= line


PNG_DEPTHS = {0: {1, 2, 4, 8, 16}, 2: {8, 16}, 3: {1, 2, 4, 8}, 4: {8, 16}, 6: {8, 16}}


PNG_RAW_LIMIT = 512 * MIB
ADAM7 = ((0, 0, 8, 8), (4, 0, 8, 8), (0, 4, 4, 8), (2, 0, 4, 4),
         (0, 2, 2, 4), (1, 0, 2, 2), (0, 1, 1, 2))


def png_passes(width, height, depth, color, interlace):
    """Keep the stride, remaining bytes and pixel width of each nonempty pass."""
    bits = depth * {0: 1, 2: 3, 3: 1, 4: 2, 6: 4}[color]
    passes = []
    for x, y, dx, dy in ADAM7 if interlace else ((0, 0, 1, 1),):
        if x < width and y < height:
            cols = (width - x + dx - 1) // dx
            rows = (height - y + dy - 1) // dy
            stride = 1 + (cols * bits + 7) // 8
            passes.append((stride, rows * stride, cols))
    return passes


class PaletteCheck:
    """Reconstruct packed indices only when not every possible index is valid."""

    def __init__(self, depth, entries):
        self.depth = depth
        self.row = bytearray()
        mask = (1 << depth) - 1
        self.valid = [all((value >> shift) & mask < entries for shift in range(0, 8, depth))
                      for value in range(256)]

    def consume(self, data, stride, remaining, columns):
        # Indexed images always use one byte per filter step, even at 1/2/4 bits.
        offset = (-remaining) % stride
        padding = (-columns * self.depth) % 8
        for pos, value in enumerate(data):
            if offset == 0:
                self.mode = value
                self.left = self.corner = 0
                self.keep = remaining - pos > stride
            else:
                i = offset - 1
                above = self.row[i] if i < len(self.row) else 0
                if self.mode == 1:
                    value += self.left
                elif self.mode == 2:
                    value += above
                elif self.mode == 3:
                    value += (self.left + above) // 2
                elif self.mode == 4:
                    # Paeth ties are resolved in left, above, upper-left order.
                    p = self.left + above - self.corner
                    a, b, c = abs(p - self.left), abs(p - above), abs(p - self.corner)
                    value += self.left if a <= b and a <= c else above if b <= c else self.corner
                value &= 255
                # Keep the padding bits for prediction, but do not interpret them as pixels.
                sample = value & (255 << padding) if offset == stride - 1 else value
                if not self.valid[sample]:
                    return False
                if self.keep:
                    if i == len(self.row):
                        self.row.append(value)
                    else:
                        self.row[i] = value
                self.left, self.corner = value, above
            offset = (offset + 1) % stride
        if len(data) == remaining:
            self.row.clear()  # Each Adam7 pass starts with an all-zero previous row.
        return True


def png_block(decoder, passes, data, indices):
    """Validate filters, row lengths and zlib framing with bounded output buffers."""
    while data:
        raw = decoder.decompress(data, CHUNK)
        if decoder.unused_data:
            return False
        data = decoder.unconsumed_tail
        while raw:
            if not passes:
                return False
            stride, left, columns = passes[0]
            take = min(left, len(raw))
            # left % stride is the offset to the next filter byte, even across blocks.
            if raw[left % stride:take:stride].translate(None, b"\0\1\2\3\4"):
                return False
            if indices is not None and not indices.consume(raw[:take], stride, left, columns):
                return False
            if take == left:
                passes.pop(0)
            else:
                passes[0] = (stride, left - take, columns)
            raw = raw[take:]
    return True


def valid_png(stream):
    """Check PNG chunks and scanlines, retaining at most one packed row."""
    if stream.read(8) != b"\x89PNG\r\n\x1a\n":
        return False
    decoder = zlib.decompressobj()
    palette = started = ended = False
    indices = None
    for index in range(65536):
        size, kind = struct.unpack(">I4s", stream.read(8))
        # Unknown ancillary chunks are allowed. A critical chunk must be understood.
        if not kind.isalpha() or (kind[:1].isupper() and kind not in (b"IHDR", b"PLTE", b"IDAT", b"IEND")):
            return False
        if (index == 0) != (kind == b"IHDR") or (kind == b"IHDR" and size != 13):
            return False
        if kind == b"IDAT":
            if ended or (color == 3 and not palette):
                return False
            started = True
        elif started:
            ended = True
        if kind == b"PLTE":
            if (palette or started or color in (0, 4) or not size or size % 3 or size > 768
                    or (color == 3 and size > 3 * 2**depth)):
                return False
            palette = True
            if color == 3 and size // 3 < 2**depth:
                indices = PaletteCheck(depth, size // 3)
        crc = zlib.crc32(kind)
        remaining = size
        while remaining:
            data = stream.read(min(remaining, CHUNK))
            if not data:
                return False
            if kind == b"IHDR":
                width, height, depth, color, compression, filtering, interlace = struct.unpack(">IIBBBBB", data)
                if (not 0 < width < 2**31 or not 0 < height < 2**31
                        or depth not in PNG_DEPTHS.get(color, ()) or compression or filtering or interlace > 1):
                    return False
                passes = png_passes(width, height, depth, color, interlace)
                if sum(size for _, size, _ in passes) > PNG_RAW_LIMIT:
                    return False
            elif kind == b"IDAT" and not png_block(decoder, passes, data, indices):
                return False
            crc = zlib.crc32(data, crc)
            remaining -= len(data)
        if stream.read(4) != struct.pack(">I", crc):
            return False
        if kind == b"IEND":
            return decoder.eof and not passes and not size and not stream.read(1)
    return False


def parse_part(member, root, on_element=None, on_value=None):
    """Stream XML. Only collect text for explicitly selected scalar values."""
    parser = expat.ParserCreate(namespace_separator="}")
    parents = []
    root_ns = ""
    value = None

    def text(chunk):
        nonlocal value
        if len(value) + len(chunk) > 64:
            invalid_data()
        value += chunk

    def start(tag, attrs):
        nonlocal root_ns, value
        ns, _, name = tag.rpartition("}")
        if not parents:
            if root is not None and name != root:
                invalid_data()
            root_ns = ns
        if on_element is None:
            parser.StartElementHandler = None
            return
        if len(parents) >= 64 or value is not None:
            invalid_data()
        # Extensions with the same local name do not define spreadsheet data.
        if ns != root_ns:
            name = None
        if on_element(parents, name, attrs):
            value = ""
            parser.CharacterDataHandler = text
        parents.append(name)

    def end(_):
        nonlocal value
        if value is not None:
            parser.CharacterDataHandler = None
            on_value(value)
            value = None
        parents.pop()

    parser.StartDoctypeDeclHandler = invalid_data
    parser.StartElementHandler = start
    if on_element is not None:
        parser.EndElementHandler = end
    for data in iter(lambda: member.read(CHUNK), b""):
        parser.Parse(data, False)
    parser.Parse(b"", True)


class SharedStrings:
    """Compare actual string entries with references independent of ZIP order."""

    def __init__(self):
        self.count = 0
        self.highest = -1
        self.shared = False
        self.seen_value = False

    def entry(self, parents, tag, attrs):
        if tag == "si" and parents == ["sst"]:
            self.count += 1

    def cell(self, parents, tag, attrs):
        if tag == "c" and parents == ["worksheet", "sheetData", "row"]:
            self.shared = attrs.get("t") == "s"
            self.seen_value = False
        if self.shared and tag == "v" and parents == ["worksheet", "sheetData", "row", "c"]:
            if self.seen_value:
                invalid_data()
            self.seen_value = True
            return True
        return False

    def reference(self, value):
        # Empty styled cells may have no value. Do not interpret an empty v as zero.
        if value == "":
            return
        value = value.strip(" \t\r\n")
        if not re.fullmatch(r"\+?[0-9]+", value):
            invalid_data()
        self.highest = max(self.highest, int(value))


def valid_xlsx(stream):
    """Match workbook sheet IDs to package members. Never extract or follow links."""
    ids = set()
    sheet_names = set()
    sheet_numbers = set()
    targets = {}

    def workbook(parents, tag, attrs):
        if parents == ["workbook", "sheets"] and tag == "sheet":
            refs = [value for key, value in attrs.items() if key.endswith("}id")]
            if len(refs) != 1 or not clean(refs[0]) or refs[0] in ids or len(ids) >= 2048:
                invalid_data()
            name = attrs.get("name")
            number = attrs.get("sheetId", "").strip(" \t\r\n")
            if (not clean(name) or len(name) > 31 or name.startswith("'") or name.endswith("'")
                    or any(ch in name for ch in r"\/:?*[]") or name.lower() in sheet_names
                    or not re.fullmatch(r"\+?[0-9]+", number)):
                invalid_data()
            # Numeric identity is independent of the relationship ID and its target.
            number = int(number)
            if not 0 < number < 2**32 or number in sheet_numbers:
                invalid_data()
            ids.add(refs[0])
            sheet_names.add(name.lower())
            sheet_numbers.add(number)

    def relationships(parents, tag, attrs):
        if parents == ["Relationships"] and tag == "Relationship":
            key = attrs.get("Id")
            if not clean(key) or key in targets or len(targets) >= 2048:
                invalid_data()
            targets[key] = None
            if (attrs.get("Type", "").endswith("/worksheet")
                    and attrs.get("TargetMode", "Internal") == "Internal"):
                target = attrs.get("Target", "")
                targets[key] = target[1:] if target.startswith("/") else "xl/" + target

    required = {"[Content_Types].xml": ("Types", None), "_rels/.rels": ("Relationships", None),
                "xl/workbook.xml": ("workbook", workbook),
                "xl/_rels/workbook.xml.rels": ("Relationships", relationships)}
    with zipfile.ZipFile(stream) as archive:
        entries = archive.infolist()
        names = set(archive.namelist())
        if (len(entries) > 2048 or len(names) != len(entries)
                or sum(item.file_size for item in entries) > 32 * MIB
                or any(item.compress_type not in (zipfile.ZIP_STORED, zipfile.ZIP_DEFLATED)
                       or item.flag_bits & 1 for item in entries)):
            return False
        sheets = {name for name in names if re.fullmatch(r"xl/worksheets/[^/\\]+\.xml", name)}
        if not sheets or not required.keys() <= names:
            return False
        strings = SharedStrings()
        required.update(dict.fromkeys(sheets, ("worksheet", strings.cell, strings.reference)))
        optional_roots = {"xl/styles.xml": "styleSheet"}
        for item in entries:
            name = item.filename
            with archive.open(item) as member:
                if name in required:
                    parse_part(member, *required[name])
                elif name == "xl/sharedStrings.xml":
                    parse_part(member, "sst", strings.entry)
                elif name.lower().endswith(".rels"):
                    parse_part(member, "Relationships")
                elif name.lower().endswith(".xml"):
                    parse_part(member, optional_roots.get(name))
                else:
                    # Read binary parts to EOF so zipfile checks their CRC too.
                    while member.read(CHUNK):
                        pass
                if member.tell() != item.file_size:
                    return False
    bound = {targets.get(key) for key in ids}
    return bool(ids) and len(bound) == len(ids) and bound <= sheets and strings.highest < strings.count



def valid_content(path, size, line):
    suffix = path.suffix.lower()
    with path.open("rb") as stream:
        if suffix == ".png":
            return not line and valid_png(stream)
        if suffix == ".xlsx":
            return not line and valid_xlsx(stream)
        if suffix == ".json":
            data = stream.read(size + 1)
            return len(data) == size and valid_json(data, line)
        return check_text(stream, suffix, line)


def file_state(info):
    return info.st_dev, info.st_ino, info.st_size, info.st_mtime_ns


def selected_path(path):
    """Keep a case-sensitive record of the caller's selected input."""
    if linked(path):
        raise ValidationError("校验输入不能使用链接")
    return str(path.resolve(strict=True))


def fingerprint(path):
    """Hash only the original length, with bounded memory even for long logs."""
    if linked(path):
        raise ValidationError("校验输入不能使用链接")
    info = path.stat()
    if not stat.S_ISREG(info.st_mode):
        raise ValidationError("校验输入不是普通文件")
    digest = hashlib.sha256()
    with path.open("rb") as stream:
        remaining = info.st_size
        while remaining:
            chunk = stream.read(min(CHUNK, remaining))
            if not chunk:
                raise ValidationError("校验期间文件发生变化")
            digest.update(chunk)
            remaining -= len(chunk)
        if stream.read(1):
            raise ValidationError("校验期间文件发生变化")
    return (*file_state(info), digest.digest())


class Inputs:
    """Keep the first observation of each input, including wildcard membership."""

    def __init__(self, root, roster):
        self.selected = {p: selected_path(p) for p in (root, roster) if p is not None}
        self.root = Path(self.selected[root])
        self.observed = {}
        self.files = {}
        self.globs = {}
        if roster is not None:
            self.observe(roster)
            self.remember(roster)

    def observe(self, path):
        # File identity is already used when excluding manifests as proof,
        # before the first read. A later fingerprint must match that decision.
        info = path.lstat()
        self.observed.setdefault(path, file_state(info))
        return info

    def remember(self, path):
        if path not in self.files:
            self.files[path] = fingerprint(path)

    def matches(self, parent, pattern):
        files = list(parent.glob(pattern))
        if not files or re.search(r"[*?\[]", pattern):
            self.globs.setdefault((parent, pattern), {file.name for file in files})
        return files

    def same_metadata(self):
        # An earlier file can change while later files are being hashed.
        # Narrow that window without another full read of every attachment.
        return (all(selected_path(p) == before for p, before in self.selected.items())
                and all(file_state(p.lstat()) == before for p, before in self.observed.items()))

    def unchanged(self):
        if any(selected_path(p) != before for p, before in self.selected.items()):
            return False
        for path, before in self.observed.items():
            observed = self.files[path][:4] if path in self.files else file_state(path.lstat())
            if observed != before:
                return False
        for path, before in self.files.items():
            if path.is_relative_to(self.root):
                parent = self.root
                for part in path.relative_to(self.root).parts:
                    parent /= part
                    if linked(parent):
                        return False
            if fingerprint(path) != before:
                return False
        return all({file.name for file in parent.glob(pattern)} == names
                   for (parent, pattern), names in self.globs.items())


def valid_file(root, name, table_ids, anchor, inputs):
    last = 0
    if anchor:
        first, last = int(anchor[0]), int(anchor[1] or anchor[0])
        if first < 1 or last < first:
            return False
    # Only the basename may use globs. Check each directory before descending.
    path = Path(name)
    if (PureWindowsPath(name).anchor or ":" in name or ".." in path.parts
            or not path.name or name.endswith(("/", "/.")) or "**" in name
            or re.search(r"[*?\[]", path.parent.as_posix())):
        return False
    parent = root
    for part in path.parent.parts:
        parent /= part
        if linked(parent) or not parent.is_dir():
            return False
    files = inputs.matches(parent, path.name)
    for file in files:
        if linked(file):
            return False
        # Windows may open "image.png." as "image.png". Use the actual suffix.
        resolved = file.resolve(strict=True)
        if not resolved.is_relative_to(root):
            return False
        info = inputs.observe(file)
        if (not stat.S_ISREG(info.st_mode) or info.st_size == 0
                or info.st_size > SIZE_LIMITS.get(resolved.suffix.lower(), info.st_size)
                or (info.st_dev, info.st_ino) in table_ids):
            return False
        inputs.remember(file)
        if not valid_content(resolved, info.st_size, last):
            return False
    return bool(files)


def expected_cases(path):
    """An independent roster protects against dropped rows and entire sources."""
    expected = defaultdict(set)
    if path is None:
        return expected
    with path.open(encoding="utf-8-sig", newline="") as stream:
        rows = csv.reader(stream, strict=True)
        if next(rows, None) != ["来源", "功能编号"]:
            raise ValidationError("预期清单须有来源、功能编号两列")
        for row in rows:
            if len(row) != 2:
                raise ValidationError(f"预期清单第 {rows.line_num} 行列数不匹配")
            if any("\x00" in field for field in row):
                raise ValidationError(f"预期清单第 {rows.line_num} 行含 NUL")
            if any(CONTROL.search(field) for field in row):
                raise ValidationError(f"预期清单第 {rows.line_num} 行来源或编号含控制字符")
            source, case = row[0], csv_key(row[1])
            if not clean(source) or not case or case in expected[source]:
                raise ValidationError(f"预期清单第 {rows.line_num} 行来源或编号为空，或同一来源重号")
            expected[source].add(case)
    if not expected:
        raise ValidationError("预期清单没有用例")
    return expected


def read_cases(root, table, inputs):
    if linked(table) or not table.is_file() or not table.resolve(strict=True).is_relative_to(root):
        raise ValidationError("清单须为验收目录内的普通文件")
    inputs.remember(table)
    with table.open(encoding="utf-8-sig", newline="") as stream:
        rows = csv.DictReader(stream, strict=True)
        raw_header = rows.fieldnames or []
        if any("\x00" in name for name in raw_header):
            raise ValidationError("表头含 NUL")
        if any(CONTROL.search(name) for name in raw_header):
            raise ValidationError("表头含控制字符")
        header = [csv_key(name) for name in raw_header]
        if not REQUIRED.issubset(header) or "" in header or len(set(header)) != len(header):
            raise ValidationError("表头缺列、列名为空或重复")
        rows.fieldnames = header
        historical = ("一级模块" in header or "二级功能" in header
                      or {"具体操作", "页面路径", "关联接口", "所需权限", "预期结果"}.issubset(header))
        if historical and not HISTORICAL.issubset(header):
            raise ValidationError("历史验收表头缺少必要列")
        records = [(rows.line_num, row) for row in rows]
        if not records:
            raise ValidationError("清单没有用例")
        return records


def discover(evidence):
    issues = []
    if not evidence.exists() or linked(evidence) or not evidence.is_dir():
        raise ValidationError("验收目录缺少有效的 evidence 子目录")
    tables = []
    for source in sorted(evidence.iterdir()):
        if linked(source):
            label = "?" if CONTROL.search(source.name) else display_key(source.name)
            issues.append(f"{label}: 验收来源不能使用链接")
            continue
        if source.is_dir():
            table = source / "cases.csv"
            if table.is_symlink() or table.exists():
                tables.append(table)
    return tables, issues


def check(root, required_sources, roster=None, *, regressions=False, ci_summary=None):
    required_sources = set(required_sources)
    if any(CONTROL.search(name) or not clean(name) for name in required_sources):
        raise ValidationError("--require-source 来源为空或含控制字符")
    inputs = Inputs(root, roster)
    root = inputs.root
    statuses = {}
    if ci_summary is not None:
        revision_file = root / "revision.txt"
        if linked(revision_file) or not revision_file.is_file():
            raise ValidationError("验收目录需要记录被测提交的 revision.txt")
        inputs.observe(revision_file)
        inputs.remember(revision_file)
        revision = revision_file.read_text(encoding="ascii").strip()
    expected = expected_cases(roster)
    excluded = []
    counts = Counter()
    evidence = root / "evidence"
    tables, source_issues = discover(evidence)
    issues = source_issues.copy()
    if not tables:
        raise ValidationError("没有找到 evidence/*/cases.csv")
    for missing in sorted(required_sources.union(expected) - {t.parent.name for t in tables}):
        if "/" in missing or "\\" in missing or PureWindowsPath(missing).drive:
            issues.append("预期来源应为单个目录名，不能包含路径")
        else:
            issues.append(f"{display_key(missing)}: 缺少 cases.csv")

    # Protect every source manifest, including aliases reached through hard links.
    table_ids = Counter((s.st_dev, s.st_ino) for s in (inputs.observe(table) for table in tables))
    if roster is not None:
        table_ids[inputs.files[roster][:2]] += 1
    if ci_summary is not None:
        table_ids[inputs.files[revision_file][:2]] += 1
    for table in tables:
        source = table.parent.name
        if CONTROL.search(source) or not clean(source):
            issues.append("验收来源目录名为空或含控制字符")
            continue
        source_text = display_key(source)
        try:
            info = table.lstat()
            if table_ids[info.st_dev, info.st_ino] > 1:
                raise ValidationError("多个清单不能共用同一文件")
            rows = read_cases(root, table, inputs)
        except (ValueError, csv.Error, OSError, RuntimeError) as exc:
            issues.append(f"{source_text}: {diagnostic(exc)}")
            continue
        # Reject controls before trimming or normalizing IDs. Never echo the
        # damaged value, even when reporting that its PASS was excluded.
        keys = []
        for _, row in rows:
            raw = row.get("功能编号") or ""
            keys.append(None if CONTROL.search(raw) else csv_key(raw))
        ids = Counter(key for key in keys if key)
        for missing in sorted(expected.get(source, set()).difference(ids)):
            issues.append(f"{source_text}/{display_key(missing)}: 缺少预期用例")
        for (line, row), case in zip(rows, keys):
            status = clean(row.get("验收状态"))
            label = f"{source_text}/{display_key(case or '?')} (cases.csv:{line})"
            errors = []
            if None in row or None in row.values():
                errors.append("列数不匹配")
            if any(isinstance(field, str) and "\x00" in field for field in row.values()):
                errors.append("字段含 NUL")
            if case is None:
                errors.append("功能编号含控制字符")
            elif not case or ids[case] != 1:
                errors.append("功能编号为空或在同一来源重复")
            if status not in STATUSES:
                errors.append("验收状态无效")
            elif (regressions or ci_summary is not None) and case in expected.get(source, ()) and status != "PASS":
                errors.append("回归模式要求预期用例通过")
            result = clean(row.get("实际结果"))
            # Full historical manifests have stricter quality rules than the five-column form.
            if "测试方式" in row:
                if status in {"PASS", "FAIL"}:
                    plain = re.sub(r"[（(][^）)]*[）)]", "", row.get("测试方式") or "")
                    methods = {part.strip() for part in re.split(r"[+＋]", plain) if part.strip()}
                    if not methods or not methods <= METHODS:
                        errors.append("测试方式不规范")
                    if VAGUE.fullmatch(csv_key(result)):
                        errors.append("实际结果过于笼统")
                if status in {"BLOCKED", "N/A"} and not result:
                    errors.append("未说明原因")
            if status in {"PASS", "FAIL"}:
                if HISTORICAL.issubset(row) and not clean(row.get("预期结果")):
                    errors.append("缺少预期结果")
                if not result:
                    errors.append("缺少实际结果")
                if status == "FAIL" and not clean(row.get("缺陷编号")):
                    errors.append("缺少缺陷编号")
                names = list(references(row.get("证据位置") or ""))
                if not names:
                    errors.append("缺少证据位置")
                for position, (name, anchor) in enumerate(names, 1):
                    try:
                        valid = valid_file(root, name, table_ids, anchor, inputs)
                    except (OSError, ValueError, RuntimeError, LookupError, EOFError, zipfile.BadZipFile,
                            csv.Error, struct.error, zlib.error, expat.ExpatError):
                        valid = False
                    if not valid:
                        errors.append(f"第 {position} 项证据文件、内容格式或行号无效")
            if errors:
                issues.append(f"{label}: {'；'.join(errors)}")
                if status == "PASS":
                    excluded.append(label)
            else:
                counts[status] += 1
                statuses[f"{source}/{case}"] = status

    try:
        stable = inputs.unchanged()
        current, current_issues = discover(evidence)
        # Windows Path equality folds case, but source IDs are case-sensitive.
        stable = (stable and current_issues == source_issues and list(map(str, current)) == list(map(str, tables))
                  and inputs.same_metadata())
    except (OSError, RuntimeError, ValueError):
        stable = False
    if not stable:
        print("校验期间输入发生变化或无法复核，请停止写入后重试", file=sys.stderr)
        return 1

    for issue in issues:
        print(issue, file=sys.stderr)
    for label in excluded:
        print(f"排除 PASS {label}", file=sys.stderr)
    print(f"清单 {len(tables)}，证据路径有效 PASS {counts['PASS']}，排除 PASS {len(excluded)}，"
          f"证据路径有效 FAIL {counts['FAIL']}，异常 {len(issues)}")
    failed = acceptance_gate.check(statuses) if regressions or ci_summary is not None else 0
    if ci_summary is not None and not issues:
        report = acceptance_gate.summary(revision, statuses)
        with ci_summary.open("x", encoding="utf-8") as out:
            out.write(report + "\n")
    return int(bool(issues or failed))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("run", type=Path, help="包含 evidence/ 的本地验收目录")
    parser.add_argument("--require-source", action="append", default=[], help="预期来源目录名，可重复")
    parser.add_argument("--expected-cases", type=Path, help="独立的预期清单 CSV，列为来源、功能编号，回归模式要求清单全部通过")
    parser.add_argument("--regressions", action="store_true", help="历史回归用例必须齐全且全部通过，其他 FAIL 也阻断")
    parser.add_argument("--ci-summary", type=Path, help="启用回归检查并新建仅含提交号、用例编号和状态的 CI 摘要")
    args = parser.parse_args()
    try:
        return check(args.run, args.require_source, args.expected_cases,
                     regressions=args.regressions, ci_summary=args.ci_summary)
    except (OSError, RuntimeError, ValueError, csv.Error) as exc:
        print(f"验收校验失败 {diagnostic(exc)}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
