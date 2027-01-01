"""Offline release prerequisites shared by local builds and CI."""

import re
import shlex
import unittest
from itertools import groupby
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]


def base_images(file):
    """Read literal image references, including FROM --platform=... stages."""
    source = (ROOT / file).read_text(encoding="utf-8")
    return re.findall(r"^[ \t]*FROM[ \t]+(?:--\S+[ \t]+)*(\S+)", source, re.I | re.M)


def stage_packages(stage):
    """Literal packages installed before the first native Go build in this stage."""
    packages = set()
    for run in re.findall(r"^[ \t]*RUN[ \t]+(.+)", stage, re.I | re.M):
        tokens = shlex.shlex(run, posix=True, punctuation_chars=";&|")
        tokens.whitespace_split = True
        for separator, command in groupby(tokens, lambda token: token in {"&&", "||", ";", "|"}):
            if separator:
                continue
            args = list(command)
            if args[:2] in (["apt-get", "install"], ["apt", "install"], ["apk", "add"]):
                packages.update(arg.split("=", 1)[0] for arg in args[2:] if not arg.startswith("-"))
            elif "CGO_ENABLED=0" not in args and any(
                pair in (("go", "install"), ("go", "build")) for pair in zip(args, args[1:])
            ):
                return packages
    return packages


class BuildContracts(unittest.TestCase):
    def test_worker_runtime_directory_matches_compose(self):
        # WORKDIR is stage-local. A directory in the Go builder does not
        # change where the final container writes its relative log paths.
        source = (ROOT / "docker/Dockerfile.worker").read_text(encoding="utf-8")
        runtime = re.split(r"^[ \t]*FROM[ \t]+", source, flags=re.I | re.M)[-1]
        locations = re.findall(r"^[ \t]*WORKDIR[ \t]+(\S+)", runtime, re.I | re.M)
        self.assertEqual(locations[-1:] or ["/"], ["/app"], "log/ must resolve under /app at runtime")

    def test_docker_go_version_supports_module(self):
        module = (ROOT / "go.mod").read_text(encoding="utf-8")
        minimum = re.search(r"^go[ \t]+(\d+)\.(\d+)(?:\.(\d+))?\b", module, re.M)
        self.assertIsNotNone(minimum, "missing Go module version")
        required = tuple(map(int, minimum.groups("0")))
        for file in ("docker/Dockerfile.api", "docker/Dockerfile.worker"):
            with self.subTest(file=file):
                images = [image for image in base_images(file)
                          if image.rsplit("/", 1)[-1].startswith("golang:")]
                self.assertTrue(images, "missing versioned Go builder")
                for image in images:
                    match = re.search(r"golang:(\d+)\.(\d+)(?:\.(\d+))?(?:[-@]|$)", image)
                    self.assertIsNotNone(match, image)
                    # A major.minor tag follows the latest patch release.
                    version = tuple(int(n) for n in match.groups() if n is not None)
                    self.assertGreaterEqual(version, required[:len(version)], image)

    def assert_native_dependencies(self, source):
        # Header packages in the final image cannot repair a broken build stage.
        stages = re.split(r"^[ \t]*FROM[ \t]+", source.replace("\\\n", " "), flags=re.I | re.M)[1:]
        self.assertGreaterEqual(len(stages), 2)
        builder, runtime = stage_packages(stages[0]), stage_packages(stages[-1])
        self.assertIn("libpcap-dev", builder)
        self.assertTrue(builder & {"gcc", "build-essential", "build-base"}, "missing C compiler")
        self.assertTrue(any(re.fullmatch(r"libpcap(?:[0-9.]+(?:t64)?)?", name) for name in runtime),
                        "missing runtime library")

    def test_worker_native_build_dependencies(self):
        # The RPC image was retired. Its former Dockerfile must satisfy the
        # same contract if it returns, as must renamed images using libpcap.
        docker = ROOT / "docker"
        worker = docker / "Dockerfile.worker"
        self.assertTrue(worker.is_file())
        for file in docker.glob("Dockerfile.*"):
            source = file.read_text(encoding="utf-8")
            if file.name in {"Dockerfile.worker", "Dockerfile.rpc"} or "libpcap" in source:
                with self.subTest(image=file.name):
                    self.assert_native_dependencies(source)

    def test_native_dependencies_must_be_available_when_used(self):
        headers = "RUN apt-get update && apt-get install -y \\\n    libpcap-dev=1.10"
        build = "RUN CGO_ENABLED=1 go install ./cmd/native"
        runtime = "RUN apt install libpcap0.8t64"
        valid = "\n".join([
            "FROM golang AS build", "RUN CGO_ENABLED=0 go build ./cmd/pure",
            "RUN apt-get install build-essential", headers, build, "FROM debian", runtime,
        ])
        self.assert_native_dependencies(valid)
        for case, broken, expected in [
            ("wrong stage", valid.replace(headers, "") + "\n" + headers, "libpcap-dev"),
            ("late", valid.replace(headers + "\n" + build, build + "\n" + headers), "libpcap-dev"),
            ("comment", valid.replace(headers, "# RUN apt install libpcap-dev"), "libpcap-dev"),
            ("compiler", valid.replace("build-essential", "git"), "missing C compiler"),
            ("runtime", valid.replace(runtime, "RUN apt install libpcap-dev"), "missing runtime"),
        ]:
            with self.subTest(case=case), self.assertRaisesRegex(AssertionError, expected):
                self.assert_native_dependencies(broken)

    def test_web_runtime_is_pinned(self):
        # Updating nginx and its base distro is a deliberate compatibility change.
        runtime = base_images("web/Dockerfile")[-1]
        self.assertRegex(runtime, r"(?:^|/)nginx(?::\d+\.\d+(?:\.\d+)?-alpine\d+\.\d+$|.*@sha256:[0-9a-f]{64}$)")
