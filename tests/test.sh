#!/usr/bin/env bash
# Run the full verifier for the SlidingWindow optimization task and score it.
#
#   OUT=/out bash /tests/test.sh
#
# Environment:
#   WORKSPACE   the candidate workspace (default /workspace)
#   BASELINE    the pristine baseline workspace (default /opt/window-baseline)
#   OUT         the directory for the evidence (default /tmp/window-evidence)
#   TESTS       the directory with the verifier (default: the directory of this script)
set -uo pipefail
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
export TESTS="${TESTS:-$HERE}"
export OUT="${OUT:-/tmp/window-evidence}"
export WORKSPACE="${WORKSPACE:-/workspace}"
export BASELINE="${BASELINE:-/opt/window-baseline}"
mkdir -p "$OUT"

python3 "$TESTS/verify.py" --workspace "$WORKSPACE" --baseline "$BASELINE" --out "$OUT" --work "${WORK_DIR:-/tmp/window-verifier}"
vrc=$?
if [ ! -f "$OUT/verifier.json" ]; then
  echo "verify.py did not produce verifier.json (exit $vrc)" >&2
  exit 2
fi
python3 "$TESTS/rubric_check.py" --verifier "$OUT/verifier.json" --report "$OUT/rubric.json" --text
rrc=$?
echo "verify_exit=$vrc rubric_exit=$rrc evidence_dir=$OUT"
exit "$rrc"
