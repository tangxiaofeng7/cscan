"""Keep query strings, authorization and referrers out of nginx access logs."""

from pathlib import Path
import re
import unittest


class AccessLogPrivacy(unittest.TestCase):
    def test_nginx_access_logs_omit_credentials(self):
        config = (Path(__file__).resolve().parents[1] / "web/nginx.conf").read_text("utf-8")
        config = re.sub(r"#.*", "", config)
        config = re.sub(r"\$\{(\w+)\}", r"$\1", config)
        formats = dict(re.findall(r"\blog_format\s+(\w+)\s+([^;]+);", config))
        safe = {"remote_addr", "time_local", "request_method", "uri", "server_protocol",
                "status", "body_bytes_sent"}

        # A server without its own access_log inherits the image's combined
        # format ($request and $http_referer). Check location overrides too.
        servers = re.split(r"\bserver\s*\{", config)[1:]
        self.assertTrue(servers)
        for server in servers:
            # Remove nested blocks from the inside out. A location's log
            # cannot protect its siblings, regardless of directive order.
            blocks = 1
            while blocks:
                server, blocks = re.subn(r"\{[^{}]*\}", "", server)
            self.assertRegex(server.split("}", 1)[0], r"\baccess_log\s+")
        for directive in re.findall(r"\baccess_log\s+([^;]+);", config):
            args = directive.split()
            if args == ["off"]:
                continue
            self.assertGreaterEqual(len(args), 2, directive)
            self.assertIn(args[1], formats)
            variables = set(re.findall(r"\$(\w+)", directive + " " + formats[args[1]]))
            self.assertFalse(variables - safe, variables - safe)


if __name__ == "__main__":
    unittest.main()
