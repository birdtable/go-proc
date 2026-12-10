# Task ci-live's shell, kept out of Taskfile.yml, whose lint refuses it.
set -eo pipefail
out="$RUNNER_TEMP/awake.log"
status=0
go test -tags live -count=1 -v -run '^TestAHold' ./awake/ > "$out" 2>&1 || status=$?
cat "$out"
passed=$(awk '/^[[:space:]]*--- PASS/ { n++ } END { print n + 0 }' "$out")
echo "awake: $passed passed, exit $status" >> "$GITHUB_STEP_SUMMARY"
if [ "$status" -ne 0 ] || [ "$passed" -ne 2 ] || grep -qE '^\s*--- (FAIL|SKIP)' "$out"; then
  exit 1
fi
