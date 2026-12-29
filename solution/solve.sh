#!/usr/bin/env bash
# Apply the reference solution to the workspace and run the visible tests.
#
#   bash /solution/solve.sh
#
# The environment variable WORKSPACE points at the candidate workspace
# (/workspace inside the container).
set -euo pipefail
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
WS="${WORKSPACE:-/workspace}"

cp "$HERE/files/flow/sliding_window.go" "$WS/flow/sliding_window.go"
cp "$HERE/files/flow/sliding_window_reference_test.go" "$WS/flow/sliding_window_reference_test.go"

cd "$WS"
gofmt -l flow
go build ./...
go vet ./...
go test ./flow -run "TestVisible|TestReference" -count=1
echo "reference solution applied to $WS"
