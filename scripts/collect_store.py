
#!/usr/bin/env python3
"""
Collect all Go source files from internal/store into one combined text file.

Features:
- Recursively collects .go files.
- Sorts files by directory and filename.
- Preserves directory structure.
- Skips empty/comment-only files.
- Adds summary and table of contents.
- Includes line counts.
- Excludes irrelevant directories.

Usage:
    python scripts/collect_store.py

    python scripts/collect_store.py \
        --root internal/store \
        --out combined_store.txt

    python scripts/collect_store.py \
        --root internal/store \
        --out combined_store.txt \
        --include-tests
"""

import argparse
import os
import sys

EXCLUDED_DIRS = {
    ".git",
    "vendor",
    "node_modules",
    "__pycache__",
    ".idea",
    ".vscode",
}

DEFAULT_EXTENSIONS = {".go"}


def is_meaningful(content):
    """True if the file contains at least one non-empty, non-comment line."""
    for line in content.splitlines():
        stripped = line.strip()

        if not stripped:
            continue

        if stripped.startswith("//"):
            continue

        if stripped.startswith("/*") or stripped.startswith("*"):
            continue

        return True

    return False


def count_lines(content):
    return len(content.splitlines())


def collect_files(root, include_tests=False):
    """Collect source files recursively."""

    collected = []

    for subdir, dirs, files in os.walk(root):

        # Exclude irrelevant directories
        dirs[:] = sorted(
            d for d in dirs
            if d not in EXCLUDED_DIRS
        )

        for filename in files:

            if not filename.endswith(".go"):
                continue

            if not include_tests and filename.endswith("_test.go"):
                continue

            path = os.path.join(subdir, filename)

            relative_path = os.path.relpath(path, root)

            collected.append((relative_path, path))

    collected.sort(key=lambda item: item[0].lower())

    return collected


def read_files(files):
    """Read files and skip empty/comment-only files."""

    collected = []

    for relative_path, path in files:

        try:
            with open(path, "r", encoding="utf-8") as f:
                content = f.read()

        except OSError as e:
            print(
                f"Error reading {path}: {e}",
                file=sys.stderr
            )
            continue

        if not is_meaningful(content):
            print(f"Skipping empty file: {relative_path}")
            continue

        collected.append({
            "relative_path": relative_path,
            "path": path,
            "content": content,
            "lines": count_lines(content),
            "directory": os.path.dirname(relative_path) or ".",
        })

    return collected


def write_combined(collected, out_file, root):

    total_lines = sum(f["lines"] for f in collected)

    directories = sorted({
        f["directory"]
        for f in collected
    })

    with open(out_file, "w", encoding="utf-8") as out:

        # Summary header
        out.write("=" * 100 + "\n")
        out.write("STORE MODULE — COMBINED SOURCE EXPORT\n")
        out.write("=" * 100 + "\n\n")

        out.write(f"Source root : {root}\n")
        out.write(f"Directories : {len(directories)}\n")
        out.write(f"Total files : {len(collected)}\n")
        out.write(f"Total lines : {total_lines}\n\n")

        # Table of contents
        out.write("-" * 100 + "\n")
        out.write("TABLE OF CONTENTS\n")
        out.write("-" * 100 + "\n")

        current_dir = None

        for file in collected:

            directory = file["directory"]

            if directory != current_dir:
                out.write(f"\n[{directory}]\n")
                current_dir = directory

            out.write(
                f"  {file['relative_path']} "
                f"({file['lines']} lines)\n"
            )

        out.write("\n")

        # File contents
        current_dir = None

        for file in collected:

            directory = file["directory"]

            if directory != current_dir:

                out.write("\n\n")
                out.write("#" * 100 + "\n")
                out.write(f"DIRECTORY: {directory}\n")
                out.write("#" * 100 + "\n")

                current_dir = directory

            # File separator
            out.write("\n")
            out.write("=" * 100 + "\n")
            out.write(
                f"FILE: {file['relative_path']} "
                f"[{file['lines']} lines]\n"
            )
            out.write("=" * 100 + "\n\n")

            out.write(file["content"])

            if not file["content"].endswith("\n"):
                out.write("\n")

    print(f"\nCombined store source written: {out_file}")
    print(f"Directories : {len(directories)}")
    print(f"Files       : {len(collected)}")
    print(f"Lines       : {total_lines}")


def main():

    parser = argparse.ArgumentParser(
        description="Collect Go source files from internal/store."
    )

    parser.add_argument(
        "--root",
        default="internal/store",
        help="Source directory (default: internal/store)"
    )

    parser.add_argument(
        "--out",
        default="combined_store.txt",
        help="Output file (default: combined_store.txt)"
    )

    parser.add_argument(
        "--include-tests",
        action="store_true",
        help="Include Go test files (*_test.go)"
    )

    args = parser.parse_args()

    if not os.path.isdir(args.root):
        print(
            f"Not a directory: {args.root}",
            file=sys.stderr
        )
        sys.exit(1)

    files = collect_files(
        args.root,
        include_tests=args.include_tests
    )

    if not files:
        print(
            f"No Go files found under {args.root}",
            file=sys.stderr
        )
        sys.exit(1)

    print(
        f"Found {len(files)} Go files under {args.root}\n"
    )

    collected = read_files(files)

    if not collected:
        print("No meaningful Go files found.", file=sys.stderr)
        sys.exit(1)

    write_combined(
        collected,
        args.out,
        args.root
    )


if __name__ == "__main__":
    main()
