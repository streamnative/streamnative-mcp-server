#!/usr/bin/env python3
# Copyright 2026 StreamNative
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

"""Fail if a Dockerfile pulls an image that isn't pinned by digest.

Checks FROM, COPY --from and RUN --mount=...,from= references. Build stages
defined earlier in the file and `scratch` are allowed. Parser directives
(# syntax=, # escape=, # check=) are refused, since they change how the rest
of the file is read.

Usage: scripts/check-dockerfile-pins.py Dockerfile [Dockerfile ...]
"""

import re
import sys

DIGEST_PINNED = re.compile(r"@sha256:[0-9a-f]{64}\Z")
DIRECTIVE = re.compile(r"\s*#\s*(syntax|escape|check)\s*=", re.I)
FROM_FLAG = re.compile(r"--(?:from|mount=.*\bfrom)=([^,\s]+)")


def unpinned(dockerfile: str) -> list[str]:
    stages: set[str] = set()
    bad = [line.strip() for line in dockerfile.splitlines() if DIRECTIVE.match(line)]
    for line in re.sub(r"\\\r?\n", " ", dockerfile).splitlines():
        words = line.strip().split()
        if not words:
            continue
        verb = words[0].upper()
        if verb in ("COPY", "ADD", "RUN"):
            for word in words[1:]:
                m = FROM_FLAG.match(word)
                if m:
                    ref = m.group(1)
                    if not ref.isdigit() and ref.lower() not in stages and not DIGEST_PINNED.search(ref):
                        bad.append(line.strip())
            continue
        if verb != "FROM":
            continue
        args = [w for w in words[1:] if not w.startswith("--")]
        if not args:
            bad.append(line.strip())
            continue
        image = args[0]
        if len(args) >= 3 and args[1].upper() == "AS":
            stages.add(args[2].lower())
        if image.lower() == "scratch" or image.lower() in stages:
            continue
        if "$" in image or not DIGEST_PINNED.search(image):
            bad.append(line.strip())
    return bad


def main(paths: list[str]) -> int:
    if not paths:
        print(__doc__.strip(), file=sys.stderr)
        return 2
    status = 0
    for path in paths:
        with open(path, encoding="utf-8") as f:
            for line in unpinned(f.read()):
                print(f"::error file={path}::not pinned by digest: {line}")
                status = 1
    if status == 0:
        print("All base images are pinned by digest: " + ", ".join(paths))
    return status


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
