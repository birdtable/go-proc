# Task ci-live's shell, kept out of Taskfile.yml, whose lint refuses it.
set -eo pipefail
# The unit job prints counts alone, so this proof of the Linux block, a program and its child held to
# their folders, is run here once more, by its name.
if [ "$RUNNER_OS" != Linux ]; then exit 0; fi
out="$RUNNER_TEMP/netblock.log"
status=0
go test -count=1 -v -run '^TestAProgramAndItsChildAreHeldToTheFoldersFromACallerWithManyThreads$' ./sandbox/cmd/netblock/ > "$out" 2>&1 || status=$?
cat "$out"
passed=$(awk '/^[[:space:]]*--- PASS/ { n++ } END { print n + 0 }' "$out")
echo "netblock: $passed passed, exit $status" >> "$GITHUB_STEP_SUMMARY"
if [ "$status" -ne 0 ] || [ "$passed" -ne 1 ] || grep -qE '^\s*--- (FAIL|SKIP)' "$out"; then
  exit 1
fi
