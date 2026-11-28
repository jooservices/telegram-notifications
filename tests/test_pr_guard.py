"""Regression checks for the repository's pull request guard."""

import importlib.util
import tempfile
import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]
SPEC = importlib.util.spec_from_file_location("pr_guard", ROOT / ".github" / "pr_guard.py")
GUARD = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(GUARD)


class GuardTest(unittest.TestCase):
    def test_hidden_heading_cannot_replace_required_section(self):
        template = "## Requirement\n\n## Jira\n"
        body = "<!-- ## Requirement -->\n## Jira\nTicket: [JOOTN-2](https://example.test/JOOTN-2)"
        self.assertTrue(GUARD.structure_problems(template, body))

    def test_visible_completed_sections_pass(self):
        template = "## Requirement\n\n## Jira\n"
        body = "## Requirement\nRecord the decision.\n## Jira\nTicket: [JOOTN-2](https://example.test/JOOTN-2)"
        self.assertEqual([], GUARD.structure_problems(template, body))

    def test_sync_sources_exist_and_round_trip(self):
        with tempfile.TemporaryDirectory() as directory:
            project = Path(directory)
            self.assertTrue(GUARD.sync(project, check_only=False))
            self.assertEqual([], GUARD.sync(project, check_only=True))


if __name__ == "__main__":
    unittest.main()
