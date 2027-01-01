"""Test-only overlays for trusted local Go history.

Install one standalone behavioral probe in each clean production snapshot.
These probes target interfaces present on BOTH revisions. They complement
the full current tests and never patch source code or turn a build failure
into a detected regression.
"""

from pathlib import Path
import subprocess


FIXTURES = Path(__file__).resolve().parent / "testdata" / "replay-go"

# Use the same snapshot for the historical catalog and retired probes.
REPLAY_BASE = "e0da6394dd6c6990718f6a74ff78be5adcdbcd2f"

# These two probes exercise a removed write API. Only historical replay
# needs them, and both revisions must receive exactly the original probe.
ARCHIVED_PROBES = {"MissingWrite", "LateRecordWrite"}

# Commit -> destination package, standalone probe, needs isolated database.
CASES = {
    "2659a6a": ("api/internal/logic", "MissingWrite", True),
    "753ea96": ("pkg/utils", "InvalidExclusions", False),
    "03e9ba4": ("api/internal/svc/sync", "DictionaryOwnership", True),
    "11da01d": ("api/internal/handler/poc", "LibraryOwnership", True),
    "2a24824": ("pkg", "LogPrivacy", False),
    "a1ccb65": ("pkg/notify", "NotifyPrivacyHTTP", False),
    # Older Go versions report the call of a t.Helper closure, which
    # cannot be distinguished from an ordinary log at the same call site.
    "8317ae1": ("pkg/notify", "NotificationOutcome", False),
    "3042163": ("api/internal/logic", "NotifyConfigWriteOnly", False),
    "d5fa8cb": ("api/internal/logic", "DashboardTaskCount", False),
    "b4aca2d": ("api/internal/svc", "ContainerLogRotation", False),
    "28f42df": ("api/internal/logic", "OrgManagement", True),
    "c980a1d": ("api/internal/logic", "ManualAssetEdit", True),
    "3a3ed89": ("api/internal/logic", "SessionInvalidation", True),
    "3b239a2": ("api/internal/handler/user", "LoginBackoff", False),
    "3ebaa03": ("api/internal/handler", "HealthDeadline", False),
    "7931119": ("api/internal/handler", "ThemeReadError", False),
    "b11b2fe": ("api/internal/logic", "ReportPublication", True),
    "485b3ae": ("api/internal/logic", "ObservationHistory", True),
    "0cd957c": ("api/internal/svc/sync", "SettingsPreserved", True),
    "a7455e4": ("api/internal/svc/sync", "SavedRules", True),
    "74eb643": ("api/internal/logic", "LateRecordWrite", True),
    "1441625": ("api/internal/logic", "ManualDecisionPreserved", True),
    "28df3ed": ("api/internal/logic", "UnsubstantiatedResolution", True),
}


def _test_file(revision: str, filename: str) -> bytes:
    return subprocess.check_output(
        ["git", "show", f"{revision}:{filename}"], cwd=Path(__file__).resolve().parents[1]
    )


def probe_source(probe: str) -> bytes:
    filename = f"{probe}.go.txt"
    if probe in ARCHIVED_PROBES:
        return _test_file(REPLAY_BASE, f"tools/testdata/replay-go/{filename}")
    return (FIXTURES / filename).read_bytes()


def install_go_fixture(stage: Path, key: str) -> tuple[str, str] | None:
    """Return package and exact test name, or None for the normal replay."""
    if key == "14ea3f8":
        # Only the first parent's heartbeat helper is independent of the new
        # resource snapshot fields. Keep it identical on both revisions.
        package = "api/internal/handler/worker"
        for revision, name in ((key + "^", "heartbeat_concurrency_test.go"), (key, "storage_name_test.go")):
            with (stage / package / name).open("xb") as dest:
                dest.write(_test_file(revision, f"{package}/{name}"))
        return package, "TestWorkerStorageNameIsolation/credential"
    if key == "e0f8771":
        # The original test is source-compatible. Only unrelated sibling
        # tests depended on newly introduced APIs in this revision.
        package = "api/internal/handler"
        filename = f"{package}/managed_settings_test.go"
        with (stage / filename).open("xb") as dest:
            dest.write(_test_file(key, filename))
        return package, "TestManagedSettingsMongo"
    if key not in CASES:
        return None
    package, probe, mongo = CASES[key]
    folder = stage / package
    with (folder / "historical_replay_test.go").open("xb") as dest:
        dest.write(probe_source(probe))
    if mongo:
        with (folder / "historical_database_test.go").open("xb") as dest:
            if probe in ("SettingsPreserved", "SavedRules"):
                # Reuse the existing test-only DB and fixture helpers verbatim.
                dest.write(_test_file("0cd957c^", f"{package}/builtin_persistence_mongo_test.go"))
            else:
                helper = (FIXTURES / "database.go.txt").read_bytes()
                # Only the test helper's package clause is different.
                dest.write(helper.replace(b"package logic", b"package " + folder.name.encode("ascii"), 1))
    return package, "TestReplay" + probe
