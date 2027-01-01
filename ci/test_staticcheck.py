import hashlib
import json
import tempfile
import unittest
from collections import Counter
from pathlib import Path

import staticcheck


class StaticcheckTests(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.root = Path(folder.name).resolve()

    def warning(self, code, span, line=1, name="sample.go"):
        prefix = "字段 ".encode()
        (self.root / name).parent.mkdir(parents=True, exist_ok=True)
        (self.root / name).write_bytes(b"\r\n" * (line - 1) + prefix + span + b"\r\n")
        start = dict(file=name, line=line, column=len(prefix) + 1)
        end = dict(start, column=start["column"] + len(span))
        return json.dumps(dict(code=code, severity="warning", location=start, end=end))

    def test_go_zero_options_are_specific(self):
        api = "api/internal/types/request.go"
        for tag in [b'`json:",optional"`', b'`json:"limit,default=12" form:"limit,default=12"`',
                    b'`json:"owner,optional" bson:"owner"`']:
            staticcheck.check([self.warning("SA5008", tag, name=api)], self.root, Counter())
            with self.assertRaisesRegex(ValueError, "SA5008"):
                staticcheck.check([self.warning("SA5008", tag, name="pkg/sample.go")], self.root, Counter())
        for tag in [b'`json:"val,optionl"`', b'`json:"limit,default="`', b'`json:"v,optional,typo"`',
                    b'`json:"x,optional" json:"y"`', b'`json:"x,optional" form:"x,unk"`']:
            with self.assertRaisesRegex(ValueError, "SA5008"):
                staticcheck.check([self.warning("SA5008", tag, name=api)], self.root, Counter())

    def test_exceptions_follow_exact_statements_and_must_expire(self):
        span = b"unused := value"
        allowed = Counter({("SA4006", "sample.go", hashlib.sha256(span).hexdigest()[:20]): 1})
        row = self.warning("SA4006", span, 50)
        staticcheck.check([row], self.root, allowed)
        for report in [[], [row, row], [self.warning("SA4006", span, name="other.go")],
                       [self.warning("SA9003", span, 50)], ["{}"]]:
            with self.assertRaises((ValueError, KeyError)):
                staticcheck.check(report, self.root, allowed)
        with self.assertRaisesRegex(ValueError, "SA4006"):
            staticcheck.check([self.warning("SA4006", b"other := value")], self.root, allowed)
        with self.assertRaisesRegex(ValueError, "SA1019"):
            staticcheck.check([self.warning("SA1019", b"legacy.OldAPI")], self.root, Counter())
        with self.assertRaisesRegex(ValueError, "SA5008"):
            staticcheck.check([self.warning("SA5008", b'`json:"v,optional"`', name="api/internal/types/request.go")
                               .replace("warning", "error")],
                              self.root, Counter())
