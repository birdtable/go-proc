# Task ci-live's shell, kept out of Taskfile.yml, whose lint refuses it.
set -eo pipefail
out="$RUNNER_TEMP/live.log"
status=0
# The daily run, started by its schedule or by hand, runs every test, with twice go's own limit of 10
# minutes. Any other run is -short, which skips a test that waits for minutes.
limit=-short
case "$GITHUB_EVENT_NAME" in schedule | workflow_dispatch) limit=-timeout=20m ;; esac
go test -tags live -count=1 -v "$limit" ./service/ > "$out" 2>&1 || status=$?
cat "$out"
passed=$(grep -cE '^\s*--- PASS' "$out" || true)
failed=$(grep -cE '^\s*--- FAIL' "$out" || true)
skipped=$(grep -cE '^\s*--- SKIP' "$out" || true)
grep -E -A1 '^\s*--- SKIP' "$out" | tr -d '\r' || true
line="live: $passed passed, $failed failed, $skipped skipped"
echo "$line"
echo "$line" >> "$GITHUB_STEP_SUMMARY"
if [ "$status" -ne 0 ] || [ "$failed" -ne 0 ] || [ "$passed" -eq 0 ]; then
  exit 1
fi
