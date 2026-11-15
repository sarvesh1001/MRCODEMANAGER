#!/usr/bin/env python3
"""
Collect all migration files (up + down) into one combined text file.

- Sorts by migration number (0001, 0002, ...), not filesystem order
- Within each migration: .up.sql first, then .down.sql
- Skips empty / near-empty files
- Adds a summary header with counts and a table of contents

Usage:
    python scripts/collect_migrations.py
    python scripts/collect_migrations.py --root migrations --out combined_migrations.txt
"""

import argparse
import os
import re
import sys

# Match files like 0001_init.up.sql, 0013_attachments_audit.down.sql, etc.
MIGRATION_RE = re.compile(r"^(\d{4})_(.+)\.(up|down)\.sql$")

# Files under this many non-comment, non-blank lines are considered empty
MIN_MEANINGFUL_LINES = 1


def parse_migration(filename):
    """Return (number, name, direction) or None if not a migration file."""
    m = MIGRATION_RE.match(filename)
    if not m:
        return None
    number = m.group(1)
    name = m.group(2)
    direction = m.group(3)  # "up" or "down"
    return number, name, direction


def is_meaningful(content):
    """True if the file has at least one non-blank, non-comment line."""
    meaningful = 0
    for line in content.splitlines():
        stripped = line.strip()
        if not stripped:
            continue
        if stripped.startswith("--"):
            continue
        meaningful += 1
        if meaningful >= MIN_MEANINGFUL_LINES:
            return True
    return False


def count_lines(content):
    return len(content.splitlines())


def collect(migrations):
    """Return list of (number, name, direction, path, content, line_count)."""
    collected = []
    for number, name, direction, path in migrations:
        try:
            with open(path, "r", encoding="utf-8") as f:
                content = f.read()
        except OSError as e:
            print(f"❌  Error reading {path}: {e}", file=sys.stderr)
            continue

        if not is_meaningful(content):
            print(f"⏭️   Skipping empty file: {path}")
            continue

        collected.append((number, name, direction, path, content, count_lines(content)))
    return collected


def write_combined(collected, out_file):
    total_lines = sum(c[5] for c in collected)
    up_count = sum(1 for c in collected if c[2] == "up")
    down_count = sum(1 for c in collected if c[2] == "down")
    unique_numbers = sorted({c[0] for c in collected})

    with open(out_file, "w", encoding="utf-8") as out:
        # ─── Header ───────────────────────────────────────────────────────
        out.write("=" * 80 + "\n")
        out.write("MIGRATIONS — COMBINED EXPORT\n")
        out.write("=" * 80 + "\n\n")
        out.write(f"Total migrations (unique numbers): {len(unique_numbers)}\n")
        out.write(f"Total files: {len(collected)}\n")
        out.write(f"  .up.sql   : {up_count}\n")
        out.write(f"  .down.sql : {down_count}\n")
        out.write(f"Total lines: {total_lines}\n\n")

        # ─── Table of contents ────────────────────────────────────────────
        out.write("-" * 80 + "\n")
        out.write("TABLE OF CONTENTS\n")
        out.write("-" * 80 + "\n")
        for number, name, direction, path, _, lines in collected:
            out.write(f"  {number}_{name}.{direction}.sql   ({lines} lines)\n")
        out.write("\n")

        # ─── File contents ────────────────────────────────────────────────
        current_number = None
        for number, name, direction, path, content, lines in collected:
            # Page break between migrations
            if current_number is not None and number != current_number:
                out.write("\n\n")

            if number != current_number:
                out.write("\n")
                out.write("╔" + "═" * 78 + "╗\n")
                out.write(f"║ MIGRATION {number} — {name}".ljust(79) + "║\n")
                out.write("╚" + "═" * 78 + "╝\n\n")
                current_number = number

            # File header
            out.write("=" * 80 + "\n")
            out.write(f"FILE: {path}   [{direction}, {lines} lines]\n")
            out.write("=" * 80 + "\n\n")

            # File body (ensure trailing newline before separator)
            out.write(content)
            if not content.endswith("\n"):
                out.write("\n")

    print(f"\n🔥 Combined migrations written: {out_file}")
    print(f"   Migrations: {len(unique_numbers)}   Files: {len(collected)}   Lines: {total_lines}")


def main():
    parser = argparse.ArgumentParser(description="Collect migration files into one combined text file.")
    parser.add_argument("--root", default="migrations", help="Migrations directory (default: migrations)")
    parser.add_argument("--out", default="combined_migrations.txt", help="Output file (default: combined_migrations.txt)")
    args = parser.parse_args()

    if not os.path.isdir(args.root):
        print(f"❌  Not a directory: {args.root}", file=sys.stderr)
        sys.exit(1)

    # Walk the tree, collect migration files as (number, name, direction, path)
    migrations = []
    for subdir, _, files in os.walk(args.root):
        for filename in files:
            parsed = parse_migration(filename)
            if parsed is None:
                continue
            number, name, direction = parsed
            path = os.path.join(subdir, filename)
            migrations.append((number, name, direction, path))

    if not migrations:
        print(f"❌  No migration files found under {args.root}", file=sys.stderr)
        sys.exit(1)

    # Sort: by number, then by direction (up before down)
    migrations.sort(key=lambda m: (m[0], 0 if m[2] == "up" else 1))

    print(f"📦 Found {len(migrations)} migration files under {args.root}\n")

    collected = collect(migrations)
    write_combined(collected, args.out)


if __name__ == "__main__":
    main()