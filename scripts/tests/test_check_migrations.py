import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

CHECK = Path(__file__).resolve().parents[1] / "check-migrations.py"


class MigrationHistoryTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.sql = self.root / "migrations"
        self.sql.mkdir()
        self.original = self.sql / "00003_old.sql"
        self.original.write_text("SELECT 3;")
        self.git("init", "-q")
        self.git("add", ".")
        self.git("-c", "user.name=test", "-c", "user.email=test@example.org",
                 "commit", "-qm", "baseline")

    def git(self, *args):
        subprocess.run(["git", *args], cwd=self.root, check=True)

    def check(self, error=None):
        result = subprocess.run([sys.executable, CHECK, "HEAD"], cwd=self.root,
                                text=True, capture_output=True)
        self.assertEqual(result.returncode, int(error is not None), result.stderr)
        if error:
            self.assertIn(error, result.stderr)

    def test_staged_and_untracked_additions(self):
        (self.sql / "00004_new.sql").touch()
        self.git("add", ".")
        (self.sql / "00005_more.sql").touch()
        self.check()
        (self.sql / "00005_duplicate.sql").touch()
        self.check("00006_description.sql")

    def test_staged_edit_hidden_by_clean_worktree(self):
        self.original.write_text("SELECT 4;")
        self.git("add", ".")
        self.git("restore", "--source=HEAD", "--worktree", "migrations")
        self.check("00003_old.sql changed")

    def test_gap(self):
        (self.sql / "00005_late.sql").touch()
        self.check("00004_description.sql")

    def test_edit_delete_and_rename(self):
        self.original.write_text("SELECT 4;")
        self.check("00003_old.sql changed")
        self.original.unlink()
        self.check("00003_old.sql changed")
        (self.sql / "00004_new.sql").write_text("SELECT 3;")
        self.git("add", "-A")
        self.check("00003_old.sql changed")
