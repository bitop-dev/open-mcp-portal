"""Check the working tree against the target branch, including untracked SQL."""

import re
import subprocess
import sys
from pathlib import Path


def git(*args):
    return subprocess.check_output(["git", *args], text=True).splitlines()


def check(base):
    previous = git("ls-tree", "--name-only", base, "migrations/")
    # Historical numbering has a gap. Only new migrations need to be consecutive.
    last = max(int(Path(name).stem.split("_", 1)[0]) for name in previous if name.endswith(".sql"))
    # The index can contain edits that have been undone only on disk.
    diff = ["--name-only", "--no-renames", "--diff-filter=MDT", base, "--", "migrations/*.sql"]
    changed = set(git("diff", *diff)) | set(git("diff", "--cached", *diff))
    for name in sorted(changed):
        yield f"{name} changed since {base}. Restore it and add a new migration."
    for path in sorted(Path("migrations").glob("*.sql")):
        if str(path) in previous:
            continue
        last += 1
        if path.is_symlink() or not path.is_file() or not re.fullmatch(
            rf"{last:05d}_[a-z0-9_]+\.sql", path.name
        ):
            yield f"{path}: expected a regular file named {last:05d}_description.sql"


if __name__ == "__main__":
    problems = list(check(sys.argv[1]))
    for problem in problems:
        print(problem, file=sys.stderr)
    sys.exit(bool(problems))
