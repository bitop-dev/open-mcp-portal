import runpy
import tempfile
import unittest
from pathlib import Path

QUALITY = Path(__file__).resolve().parents[1] / "check-go-quality.py"
client_dependency_problems = runpy.run_path(str(QUALITY))["client_dependency_problems"]


class ClientDependenciesTest(unittest.TestCase):
    def test_transitive_server_imports(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "go.mod").write_text("module example.org/portal\n\ngo 1.22\n")

            def package(name, dependency=None):
                directory = root / name
                directory.mkdir(parents=True, exist_ok=True)
                code = "package example\n"
                if dependency:
                    code += f'import _ "example.org/portal/{dependency}"\n'
                (directory / "example.go").write_text(code)

            package("cmd/omp", "internal/cli")
            package("internal/cli", "pkg/ompclient")
            package("pkg/ompclient", "pkg/shared")
            package("pkg/shared")
            self.assertEqual(list(client_dependency_problems(root)), [])

            package("internal/store/dbgen")
            (root / "pkg/shared/dependency_windows.go").write_text(
                'package example\nimport _ "example.org/portal/internal/store/dbgen"\n'
            )
            problems = list(client_dependency_problems(root))
            self.assertTrue(any(p.startswith("windows/amd64:") for p in problems))
            self.assertFalse(any(p.startswith(("linux/", "darwin/")) for p in problems))
            for name in ("cmd/omp", "pkg/ompclient"):
                self.assertTrue(any(f"{name} depends on example.org/portal/internal/store/dbgen" in p
                                    for p in problems), problems)
