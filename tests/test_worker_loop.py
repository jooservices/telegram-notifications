"""Exercise the packaged supervisor loop without a Telegram credential."""

import os
from pathlib import Path
import signal
import subprocess
import tempfile
import time
import unittest


ROOT = Path(__file__).resolve().parents[1]
RUNNER = ROOT / "deploy" / "systemd" / "run-worker-loop.sh"
UNIT = ROOT / "deploy" / "systemd" / "telegram-notifications-worker@.service"


class WorkerLoopTest(unittest.TestCase):
    def fake_worker(self, directory, body):
        path = Path(directory) / "worker"
        path.write_text("#!/bin/sh\n" + body + "\n")
        path.chmod(0o700)
        return path

    def start(self, worker, interval="1", **extra):
        env = os.environ.copy()
        env["WORKER_POLL_SECONDS"] = interval
        env.update(extra)
        return subprocess.Popen(
            [str(RUNNER), str(worker)],
            env=env,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.PIPE,
            start_new_session=True,
        )

    def test_repeats_with_bounded_interval_and_stops_as_group(self):
        with tempfile.TemporaryDirectory() as directory:
            stamps = Path(directory) / "stamps"
            worker = self.fake_worker(directory, f"date +%s%N >> '{stamps}'")
            process = self.start(worker)
            try:
                deadline = time.monotonic() + 5
                while time.monotonic() < deadline and (
                    not stamps.exists() or len(stamps.read_text().splitlines()) < 2
                ):
                    time.sleep(0.05)
                self.assertTrue(stamps.exists(), "worker never ran")
                readings = [int(value) for value in stamps.read_text().splitlines()]
                self.assertGreaterEqual(len(readings), 2)
                self.assertGreaterEqual(readings[1] - readings[0], 900_000_000)
            finally:
                os.killpg(process.pid, signal.SIGTERM)
                process.communicate(timeout=3)
            self.assertEqual(process.returncode, 0)

    def test_child_failure_exits_nonzero_for_systemd_restart_AC2(self):
        with tempfile.TemporaryDirectory() as directory:
            worker = self.fake_worker(directory, "exit 7")
            process = self.start(worker)
            process.communicate(timeout=3)
            self.assertEqual(process.returncode, 7)

    def test_two_instances_invoke_the_same_worker_independently(self):
        with tempfile.TemporaryDirectory() as directory:
            stamps = Path(directory) / "instances"
            worker = self.fake_worker(directory, f"echo $$ >> '{stamps}'")
            processes = [self.start(worker), self.start(worker)]
            try:
                deadline = time.monotonic() + 3
                while time.monotonic() < deadline and (
                    not stamps.exists()
                    or len(set(stamps.read_text().splitlines())) < 2
                ):
                    time.sleep(0.05)
                self.assertTrue(stamps.exists())
                self.assertGreaterEqual(len(set(stamps.read_text().splitlines())), 2)
            finally:
                for process in processes:
                    os.killpg(process.pid, signal.SIGTERM)
                for process in processes:
                    process.communicate(timeout=3)

    def test_group_shutdown_stops_a_running_child_AC2(self):
        with tempfile.TemporaryDirectory() as directory:
            ready = Path(directory) / "ready"
            stopped = Path(directory) / "stopped"
            worker = self.fake_worker(
                directory,
                f"trap \"touch '{stopped}'; exit 0\" TERM\ntouch '{ready}'\nsleep 10",
            )
            process = self.start(worker)
            try:
                deadline = time.monotonic() + 3
                while time.monotonic() < deadline and not ready.exists():
                    time.sleep(0.05)
                self.assertTrue(ready.exists())
                os.killpg(process.pid, signal.SIGTERM)
                process.communicate(timeout=3)
                self.assertTrue(stopped.exists(), "child missed group shutdown")
            finally:
                if process.poll() is None:
                    os.killpg(process.pid, signal.SIGTERM)
                    process.communicate(timeout=3)

    def test_rejects_invalid_interval_before_invoking_child_AC2(self):
        with tempfile.TemporaryDirectory() as directory:
            marker = Path(directory) / "called"
            worker = self.fake_worker(directory, f"touch '{marker}'")
            for interval in ("0", "000", "61", "0.1", "invalid"):
                with self.subTest(interval=interval):
                    process = self.start(worker, interval=interval)
                    process.communicate(timeout=3)
                    self.assertEqual(process.returncode, 2)
                    self.assertFalse(marker.exists())

    def test_rejects_missing_worker(self):
        process = self.start("/does/not/exist")
        process.communicate(timeout=3)
        self.assertEqual(process.returncode, 2)

    def test_unit_has_bounded_restart_and_group_shutdown_AC2(self):
        unit = UNIT.read_text()
        self.assertIn("Restart=on-failure", unit)
        self.assertIn("RestartSec=5s", unit)
        self.assertIn("KillMode=control-group", unit)
        self.assertIn("TimeoutStopSec=40s", unit)
        self.assertIn("EnvironmentFile=/etc/telegram-notifications/telegram-notifications.env", unit)


if __name__ == "__main__":
    unittest.main()
