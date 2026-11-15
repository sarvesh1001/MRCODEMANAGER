#!/usr/bin/env python3
"""
Collect ONLY the .up.sql migration files into one combined text file.
This is what actually runs when you execute `make migrate-up`.

- Sorts by migration number (0001, 0002, ...)
- Skips .down.sql files entirely
- Skips empty files
- Adds a summary header

Usage:
    python scripts/collect_migrations_up.py
    python scripts/collect_migrations_up.py --root migrations --out migrations_up.txt
"""

import argparse
import os
import re
import sys

UP_RE = re.compile(r"^(\d{4})_(.+)\.up\.sql$")


def is_meaningful(content):
    for line in content.splitlines():
        stripped = line.strip()
        if stripped and not stripped.startswith("--"):
            return True
    return False


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--root", default="migrations")
    parser.add_argument("--out", default="migrations_up.txt")
    args = parser.parse_args()

    if not os.path.isdir(args.root):
        print(f"❌  Not a directory: {args.root}", file=sys.stderr)
        sys.exit(1)

    files = []
    for subdir, _, filenames in os.walk(args.root):
        for filename in filenames:
            m = UP_RE.match(filename)
            if not m:
                continue
            number, name = m.group(1), m.group(2)
            files.append((number, name, os.path.join(subdir, filename)))

    if not files:
        print(f"❌  No .up.sql files found under {args.root}", file=sys.stderr)
        sys.exit(1)

    files.sort(key=lambda f: f[0])

    total_lines = 0
    with open(args.out, "w", encoding="utf-8") as out:
        out.write("=" * 80 + "\n")
        out.write("MIGRATIONS — UP ONLY (what runs on `migrate up`)\n")
        out.write("=" * 80 + "\n\n")
        out.write(f"Total migrations: {len(files)}\n\n")

        out.write("-" * 80 + "\n")
        out.write("TABLE OF CONTENTS\n")
        out.write("-" * 80 + "\n")
        for number, name, path in files:
            out.write(f"  {number}_{name}.up.sql\n")
        out.write("\n")

        for number, name, path in files:
            try:
                with open(path, "r", encoding="utf-8") as f:
                    content = f.read()
            except OSError as e:
                print(f"❌  Error reading {path}: {e}", file=sys.stderr)
                continue

            if not is_meaningful(content):
                print(f"⏭️   Skipping empty file: {path}")
                continue

            lines = len(content.splitlines())
            total_lines += lines

            out.write("\n" + "=" * 80 + "\n")
            out.write(f"FILE: {path}   [{lines} lines]\n")
            out.write("=" * 80 + "\n\n")
            out.write(content)
            if not content.endswith("\n"):
                out.write("\n")

    print(f"\n🔥 Combined up-only migrations: {args.out}")
    print(f"   Migrations: {len(files)}   Lines: {total_lines}")


if __name__ == "__main__":
    main()