"""Exercise the development launchers without starting Docker, Go or npm."""

import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


def launcher_env():
    return {k: v for k, v in os.environ.items()
            if not k.upper().startswith(("CSCAN_", "DOCKER_", "BASH_", "CLEAN_DEV_"))}


@unittest.skipUnless(shutil.which("bash"), "requires Bash")
class ShellLauncher(unittest.TestCase):
    def test_temporary_settings_only_reach_backend_children(self):
        mock = r"""
            # The launcher uses exec in subshells. Keep all three commands
            # inside this shell so no real service or package manager runs.
            exec() { "$@"; }
            go() {
                if [[ $2 == api/* && ${CSCAN_JWT_SECRET:-} == jwt-fixture && ${CSCAN_AI_CONFIG_KEY:-} == ai-fixture ]]; then
                    touch api.received
                fi
                if [[ $2 == worker/* && -n "${CSCAN_JWT_SECRET+x}${CSCAN_AI_CONFIG_KEY+x}" ]]; then
                    touch worker.inherited
                fi
                printf '%s|%s|%s|%s' "$CSCAN_DEV" "$CSCAN_ALLOW_PLAINTEXT" \
                    "$CSCAN_MONGO_URI" "$CSCAN_WORKER_KEY" > "${2%%/*}.settings"
            }
            assert_private() {
                if [[ -n "${CSCAN_WORKER_KEY:-}${CSCAN_DEV:-}${CSCAN_ALLOW_PLAINTEXT:-}${CSCAN_MONGO_URI:-}${CSCAN_JWT_SECRET+x}${CSCAN_AI_CONFIG_KEY+x}" ]]; then
                    touch "$PROJECT_ROOT/unexpected"
                fi
            }
            docker() { if [[ -z "${CSCAN_JWT_SECRET:-}" ]]; then assert_private; fi; }
            npm() {
                assert_private
                mkdir -p node_modules/.bin
                printf '#!/bin/sh\n' > node_modules/.bin/vite
                chmod +x node_modules/.bin/vite
                echo "$1" >> ../npm.calls
            }
            source ./dev.sh
        """
        env = launcher_env()
        with tempfile.TemporaryDirectory() as work:
            root = Path(work)
            (root / "web").mkdir()
            shutil.copyfile(Path(__file__).resolve().parents[1] / "dev.sh", root / "dev.sh")
            (root / "mock.sh").write_bytes(mock.encode("ascii"))
            run = subprocess.run([shutil.which("bash"), "--noprofile", "--norc", "mock.sh"],
                                 cwd=root, env=env, capture_output=True, timeout=30)
            self.assertEqual(run.returncode, 0)
            self.assertFalse((root / "unexpected").exists())
            self.assertEqual((root / "npm.calls").read_text().splitlines(), ["install", "run"])
            api = (root / "api.settings").read_bytes()
            self.assertRegex(api, rb"^1\|1\|mongodb://127\.0\.0\.1:27017\|[a-f0-9]{48}$")
            self.assertEqual((root / "worker.settings").read_bytes(), api)
            self.assertNotIn(api.split(b"|")[-1], run.stdout + run.stderr)

            # Shared settings reach both Go processes. Only the API gets its keys.
            (root / "web/node_modules/.bin/vite").unlink()
            env.update(CSCAN_DEV="0", CSCAN_ALLOW_PLAINTEXT="0",
                       CSCAN_JWT_SECRET="jwt-fixture", CSCAN_AI_CONFIG_KEY="ai-fixture",
                       CSCAN_MONGO_URI="mongodb://fixture", CSCAN_WORKER_KEY="fixture key")
            run = subprocess.run(run.args, cwd=root, env=env, capture_output=True, timeout=30)
            self.assertEqual(run.returncode, 0)
            self.assertFalse((root / "unexpected").exists())
            self.assertTrue((root / "api.received").exists())
            self.assertFalse((root / "worker.inherited").exists(), "Worker inherited API-only settings")
            for service in ("api", "worker"):
                self.assertEqual((root / f"{service}.settings").read_text(), "0|0|mongodb://fixture|fixture key")
            for value in (b"fixture key", b"jwt-fixture", b"ai-fixture"):
                self.assertFalse(value in run.stdout + run.stderr, "Launcher printed a private setting")


@unittest.skipUnless(shutil.which("pwsh") or shutil.which("powershell"), "requires PowerShell")
class PowerShellLauncher(unittest.TestCase):
    def test_api_settings_are_scoped_and_restored(self):
        mock = r"""
            $ErrorActionPreference = 'Stop'
            function docker-compose {
                if ($args -contains 'down') { $calls.down++ }
                if ($args -contains '-v') { throw 'Unexpected volume removal' }
                $global:LASTEXITCODE = 0
            }
            function Start-Process {
                $calls.started++
                if ($calls.started -eq 1) {
                    if ($env:CSCAN_JWT_SECRET -cne 'jwt-fixture' -or $env:CSCAN_AI_CONFIG_KEY -cne 'ai-fixture') {
                        throw 'Missing API settings'
                    }
                } elseif ((Test-Path Env:CSCAN_JWT_SECRET) -or (Test-Path Env:CSCAN_AI_CONFIG_KEY)) {
                    if ($calls.started -eq 2) { [Console]::WriteLine('WORKER_INHERITED') }
                    else { throw 'Unexpected npm settings' }
                }
                if ($calls.started -eq $failAt) { throw 'Simulated startup failure' }
                [pscustomobject]@{ Id = $calls.started; HasExited = $false }
            }
            function taskkill { $calls.stopped++ }
            function Get-Content { 'Local: http://localhost:7777/' }
            function Wait-Process { process {} }
            foreach ($failAt in 0, 2, 3) {
                $calls = @{ started = 0; stopped = 0; down = 0 }
                try {
                    & ./dev.ps1
                    if ($failAt) { throw 'Expected startup failure' }
                } catch {
                    if (!$failAt -or $_.Exception.Message -cne 'Simulated startup failure') { throw }
                }
                $expected = if ($failAt) { $failAt - 1 } else { 3 }
                if ($calls.stopped -ne $expected -or $calls.down -ne 1) { throw 'Unexpected cleanup' }
                if ($env:CSCAN_JWT_SECRET -cne 'jwt-fixture' -or $env:CSCAN_AI_CONFIG_KEY -cne 'ai-fixture') {
                    throw 'Caller settings changed'
                }
            }
        """
        env = launcher_env()
        env.update(CSCAN_JWT_SECRET="jwt-fixture", CSCAN_AI_CONFIG_KEY="ai-fixture")
        with tempfile.TemporaryDirectory() as work:
            root = Path(work)
            shutil.copyfile(Path(__file__).resolve().parents[1] / "dev.ps1", root / "dev.ps1")
            shell = shutil.which("pwsh") or shutil.which("powershell")
            run = subprocess.run([shell, "-NoProfile", "-NonInteractive", "-Command", mock],
                                 cwd=root, env=env, capture_output=True, timeout=30)
            self.assertEqual(run.returncode, 0)
            self.assertFalse(b"WORKER_INHERITED" in run.stdout, "Worker inherited API-only settings")
            for value in (b"jwt-fixture", b"ai-fixture"):
                self.assertFalse(value in run.stdout + run.stderr, "Launcher printed a private setting")
