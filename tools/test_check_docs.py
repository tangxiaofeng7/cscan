import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import Mock

if __package__:
    from . import check_docs
else:
    import check_docs


class MarkdownTableTests(unittest.TestCase):
    def check(self, text):
        document = Mock()
        document.name = "README.md"
        document.read_text.return_value = text
        return list(check_docs.check_document(document))

    def test_extra_column_hides_the_final_cell(self):
        # d7a2378 split one description into two cells under a three-column header.
        table = "| 模块 | 功能 | 工具 |\n|------|------|------|\n"
        self.assertEqual(self.check(table + "| 展示 | 搜索、分页 | 表格控件 |"), [])
        errors = self.check(table + "| 展示 | 搜索 | 分页 | 表格控件 |")
        self.assertEqual(len(errors), 1)
        self.assertIn("README.md:3", errors[0])
        self.assertIn("4 列", errors[0])
        self.assertIn("3 列", errors[0])

    def test_optional_edges_and_escaped_pipes(self):
        for left in ("", "|"):
            for right in ("", "|"):
                with self.subTest(left=left, right=right):
                    table = f"{left} 名称 | 示例 {right}\n{left} :--- | ---: {right}\n"
                    valid = table + fr"{left} a\|b | `x\|y` {right}" + "\n| 短行 |\n"
                    self.assertEqual(self.check(valid), [])
                    # GFM requires escaping even inside inline code.
                    errors = self.check(valid + f"{left} name | `x|y` {right}")
                    self.assertEqual(len(errors), 1)
                    self.assertIn("README.md:5", errors[0])

    def test_empty_cells_and_a_final_escaped_pipe_are_not_edge_delimiters(self):
        table = "name | example\n| --- | --- |\n"
        self.assertEqual(self.check(table + r"a | b\|"), [])
        for row in ("|| a | b |", "| a || b |"):
            with self.subTest(row=row):
                self.assertEqual(len(self.check(table + row)), 1)

    def test_fences_and_other_blocks_do_not_form_or_extend_tables(self):
        table = "one | two\n--- | ---\n"
        bad = "a | b | c\n"
        for fence in ("````", "~~~~"):
            with self.subTest(fence=fence):
                text = table + fence + "md\n" + table + fence[:3] + "\n" + table + bad + fence + "\n"
                self.assertEqual(self.check(text + bad), [])
                self.assertEqual(len(self.check(text + table + bad)), 1)
        for end in ("", "# Heading", "> Quote", "- List", "---"):
            self.assertEqual(self.check(table + end + "\n" + bad), [])
        self.assertEqual(self.check("one | two\nnot | a delimiter\n" + bad), [])
        self.assertEqual(self.check("one | two\n--- | --- | ---\n" + bad), [])


class TranslationTests(unittest.TestCase):
    def test_placeholders_can_move_but_cannot_be_lost_or_renamed(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            for locale, text in (("zh-CN", "{name} 共有 {0} 项"), ("en-US", "{0} for {name} {'@'}")):
                (root / f"{locale}.json").write_text(json.dumps({"nested": {"info": text}}), encoding="utf8")
            self.assertEqual(list(check_docs.check_locales(root)), [])
            for value in ("{name}", "{0} for {title}", "{1} for {name}", None, 7):
                with self.subTest(value=value):
                    (root / "en-US.json").write_text(json.dumps({"nested": {"info": value}}), encoding="utf8")
                    self.assertIn("nested.info", " ".join(check_docs.check_locales(root)))


class LogGuideTests(unittest.TestCase):
    def test_advertised_log_messages_must_exist_on_both_ends(self):
        guide = "Worker 通信通过 WebSocket 传递 AUTH/PING/CONTROL 消息"
        self.assertEqual(list(check_docs.check_log_guide(guide)), [])
        broken = guide.replace("PING", "PING/LOG_BATCH") + "\nWorkerLogWriter\nWorkerLogs.vue 实时日志"
        errors = "\n".join(check_docs.check_log_guide(broken))
        for text in ("wsclient.go", "wshandler.go", "LOG_BATCH", "WorkerLogWriter", "WorkerLogs.vue"):
            self.assertIn(text, errors)

    def test_retired_log_copy_cannot_move_to_a_different_key(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            for lang, old in (("zh-CN", "通过 WebSocket 推送日志"), ("en-US", "Worker pushes logs via WebSocket")):
                messages = {"worker": {"renamed": old, "noLogsYet": "No logs yet"}}
                (root / f"{lang}.json").write_text(json.dumps(messages), encoding="utf8")
            errors = list(check_docs.check_locales(root))
            self.assertEqual(len(errors), 2)
            self.assertTrue(all("worker.renamed" in error for error in errors))
