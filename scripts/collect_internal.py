
#!/usr/bin/env python3
import argparse
import os
import subprocess
import sys
import tempfile

GO_HELPER = r'''
package main

import (
	"go/parser"
	"go/token"
	"go/format"
	"os"
)

func main() {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, os.Args[1], nil, 0)
	if err != nil {
		panic(err)
	}
	if err := format.Node(os.Stdout, fset, f); err != nil {
		panic(err)
	}
}
'''

def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--root", default="internal")
    parser.add_argument("--out", default="internal_combined.txt")
    parser.add_argument("--tests", action="store_true")
    args = parser.parse_args()

    if not os.path.isdir(args.root):
        sys.exit(f"Not a directory: {args.root}")

    files = []

    for subdir, _, filenames in os.walk(args.root):
        for filename in filenames:
            if filename.endswith(".go"):
                if not args.tests and filename.endswith("_test.go"):
                    continue
                files.append(os.path.join(subdir, filename))

    files.sort()

    if not files:
        sys.exit("No Go files found")

    with tempfile.TemporaryDirectory() as temp:
        helper = os.path.join(temp, "main.go")
        binary = os.path.join(temp, "strip-comments")

        with open(helper, "w", encoding="utf-8") as f:
            f.write(GO_HELPER)

        result = subprocess.run(
            ["go", "build", "-o", binary, helper],
            capture_output=True,
            text=True
        )

        if result.returncode != 0:
            sys.exit(result.stderr)

        output = []

        for path in files:
            result = subprocess.run(
                [binary, path],
                capture_output=True,
                text=True
            )

            if result.returncode != 0:
                sys.exit(f"Error processing {path}:\n{result.stderr}")

            output.append(result.stdout.strip())

        with open(args.out, "w", encoding="utf-8") as f:
            f.write("\n".join(output))

    print(f"Collected {len(files)} Go files into {args.out}")

if __name__ == "__main__":
    main()
