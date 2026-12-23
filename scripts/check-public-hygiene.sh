#!/usr/bin/env bash
# Copyright 2026 Google LLC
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

# Generic public-repository hygiene checks (safe to commit publicly).
# Pair with gitleaks for credential scanning and a private maintainer
# pre-push hook stored outside this repository for org-specific terms.

set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

FAIL=0

check_pattern() {
  local label="$1"
  local pattern="$2"
  shift 2
  local matches
  if matches="$(git grep -nEI "$pattern" -- "$@" ':!scripts/check-public-hygiene.sh' 2>/dev/null)"; then
    echo "FAIL [$label]:"
    echo "$matches"
    FAIL=1
  fi
}

# Local workstation absolute paths and file:// links
check_pattern "local-home-path" '(/Users/[A-Za-z0-9._-]+/|/home/[A-Za-z0-9._-]+/|/usr/local/[^/]+/home/|file:///)' .

# RFC 1918 private IPs outside fixtures, tests, and Terraform examples
check_pattern "private-ip" '\b(10\.[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}|172\.(1[6-9]|2[0-9]|3[0-1])\.[0-9]{1,3}\.[0-9]{1,3}|192\.168\.[0-9]{1,3}\.[0-9]{1,3})\b' \
  . ':!fixtures/**' ':!examples/**' ':!*_test.go'

# Disallowed product phrasing in documentation
check_pattern "brand-name" 'Google Cloud Apigee' '*.md' 'docs/**' '.agents/**'

# Disallow em-dashes and en-dashes in docs and skills
if python3 - <<'PY'
import pathlib, subprocess, sys
files = subprocess.check_output(["git", "ls-files"], text=True).splitlines()
bad = []
for f in files:
    if not (f.endswith(".md") or f.endswith(".yaml") or f.endswith(".yml")):
        continue
    p = pathlib.Path(f)
    if not p.is_file():
        continue
    for idx, line in enumerate(p.read_text(encoding="utf-8", errors="ignore").splitlines(), 1):
        if "\u2014" in line or "\u2013" in line:
            bad.append(f"{f}:{idx}")
if bad:
    print("FAIL [em-or-en-dash]:")
    for item in bad:
        print(f"  {item}")
    sys.exit(1)
PY
then
  :
else
  FAIL=1
fi

if [ "$FAIL" -ne 0 ]; then
  echo "Public hygiene check failed."
  exit 1
fi

echo "Public hygiene check passed."
