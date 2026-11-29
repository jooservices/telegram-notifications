"""Keep executable runbook references aligned with the repository contract."""

from pathlib import Path
import re
import unittest


ROOT = Path(__file__).resolve().parents[1]
RUNBOOK = ROOT / "docs" / "operations.md"


class OperationsRunbookTest(unittest.TestCase):
    def test_local_links_resolve(self):
        runbook = RUNBOOK.read_text()
        links = re.findall(r"\]\(([^)]+)\)", runbook)
        local_links = [link for link in links if not link.startswith("https://")]
        self.assertTrue(local_links)
        for link in local_links:
            with self.subTest(link=link):
                self.assertTrue((RUNBOOK.parent / link).is_file())

    def test_documented_http_routes_exist_in_openapi(self):
        runbook = RUNBOOK.read_text()
        contract = (ROOT / "api" / "openapi.yaml").read_text()
        routes = {
            route.split("?", 1)[0]
            for route in re.findall(r"(?:GET|POST|PUT) (/\S+?)`", runbook)
        }
        self.assertTrue(routes)
        declared = set(re.findall(r"^  (/[^:]+):$", contract, re.MULTILINE))
        self.assertFalse(routes - declared, f"Undeclared routes: {routes - declared}")


if __name__ == "__main__":
    unittest.main()
