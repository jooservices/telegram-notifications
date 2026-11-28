"""Combine Go unit and process coverage, then enforce complete statement coverage."""

import pathlib
import sys


def read_profile(path: pathlib.Path) -> dict[str, tuple[int, int]]:
    lines = path.read_text(encoding="utf-8").splitlines()
    if not lines or lines[0] != "mode: set":
        raise ValueError(f"unsupported Go coverage profile: {path}")
    blocks = {}
    for line in lines[1:]:
        location, statements, count = line.rsplit(" ", 2)
        block = (int(statements), int(count))
        previous = blocks.get(location)
        if previous and previous[0] != block[0]:
            raise ValueError(f"conflicting coverage block: {location}")
        blocks[location] = (block[0], max(block[1], previous[1] if previous else 0))
    return blocks


def main() -> int:
    if len(sys.argv) != 3:
        raise SystemExit("usage: check_coverage.py UNIT_PROFILE PROCESS_PROFILE")
    merged = {}
    for path in map(pathlib.Path, sys.argv[1:]):
        for location, (statements, count) in read_profile(path).items():
            previous = merged.get(location)
            if previous and previous[0] != statements:
                raise ValueError(f"conflicting coverage block: {location}")
            merged[location] = (statements, max(count, previous[1] if previous else 0))
    uncovered = [location for location, (_, count) in merged.items() if count == 0]
    total = sum(statements for statements, _ in merged.values())
    covered = sum(statements for statements, count in merged.values() if count)
    print(f"Go statement coverage: {covered}/{total}")
    if uncovered:
        print("Uncovered blocks:", *uncovered, sep="\n", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
