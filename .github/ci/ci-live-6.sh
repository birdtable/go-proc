# Task ci-live's shell, kept out of Taskfile.yml, whose lint refuses it.
set -eo pipefail
# screen reads the I/O Registry on macOS alone, so its live row is built there alone.
if [ "$RUNNER_OS" != macOS ]; then exit 0; fi
# The registry's keys are not documented, so the log says which macOS had them.
echo "macOS $(sw_vers -productVersion) ($(sw_vers -buildVersion))"
out="$RUNNER_TEMP/screen.log"
status=0
go test -tags live -count=1 -v -run '^TestLiveBothAnswers' ./screen/ > "$out" 2>&1 || status=$?
cat "$out"
passed=$(awk '/^[[:space:]]*--- PASS/ { n++ } END { print n + 0 }' "$out")
echo "screen: $passed passed, exit $status" >> "$GITHUB_STEP_SUMMARY"
if [ "$status" -ne 0 ] || [ "$passed" -ne 1 ] || grep -qE '^\s*--- (FAIL|SKIP)' "$out"; then
  exit 1
fi
