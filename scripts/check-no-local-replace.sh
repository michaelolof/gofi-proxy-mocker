#!/usr/bin/env bash
# Fails if go.mod contains a filesystem replace directive. Local sibling-repo
# development must go through go.work, never a committed replace, so a
# published `go get` of this module always resolves real tagged dependencies.
set -euo pipefail

cd "$(dirname "$0")/.."

if grep -Eq '^\s*replace\s+.*=>\s*(\.\.?/|/)' go.mod; then
	echo "go.mod contains a local filesystem replace directive:" >&2
	grep -En '^\s*replace\s+.*=>\s*(\.\.?/|/)' go.mod >&2
	exit 1
fi

echo "go.mod has no local filesystem replace directive."
