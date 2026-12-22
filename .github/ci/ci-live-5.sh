# Task ci-live's shell, kept out of Taskfile.yml, whose lint refuses it.
set -eo pipefail
# load.Busy reads Windows' counters alone, so its live rows are built there alone.
if [ "$RUNNER_OS" != Windows ]; then exit 0; fi
out="$RUNNER_TEMP/load.log"
status=0
go test -tags live -count=1 -v -run '^TestBusyLive' ./load/ > "$out" 2>&1 || status=$?
cat "$out"
passed=$(awk '/^[[:space:]]*--- PASS/ { n++ } END { print n + 0 }' "$out")
echo "load: $passed passed, exit $status" >> "$GITHUB_STEP_SUMMARY"
if [ "$status" -ne 0 ] || [ "$passed" -ne 2 ] || grep -qE '^\s*--- (FAIL|SKIP)' "$out"; then
  exit 1
fi
