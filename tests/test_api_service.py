"""Check that the packaged API can be supervised without a source checkout."""

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[1]


class APIServiceUnitTest(unittest.TestCase):
    def test_api_unit_has_protected_environment_and_bounded_stop_AC3(self):
        unit = (ROOT / "deploy/systemd/telegram-notifications-api.service").read_text()
        self.assertIn("User=telegram-notifications", unit)
        self.assertIn("EnvironmentFile=/etc/telegram-notifications/telegram-notifications.env", unit)
        self.assertIn("ExecStart=/opt/telegram-notifications/bin/telegram-notifications-api", unit)
        self.assertIn("Restart=on-failure", unit)
        self.assertIn("RestartSec=5s", unit)
        self.assertIn("TimeoutStopSec=15s", unit)
        self.assertIn("ProtectSystem=strict", unit)
        self.assertIn("ProtectHome=yes", unit)
        self.assertNotIn("go run", unit)


if __name__ == "__main__":
    unittest.main()
