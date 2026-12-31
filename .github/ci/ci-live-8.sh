# Task ci-live's shell, kept out of Taskfile.yml, whose lint refuses it.
set -eo pipefail
# A tree that leaves its unit needs a systemd user manager, which only Linux has.
if [ "$RUNNER_OS" != Linux ]; then exit 0; fi
bash .github/ci/user-manager.sh
# The log says which systemd the rows were seen on.
systemd-run --version | head -n 1
out="$RUNNER_TEMP/leave-unit.log"
status=0
go test -tags live -count=1 -v -run '^(TestATreeThatLeavesItsUnitOutlivesItsStop|TestATreeThatLeavesItsUnitIsStartedAsAnyOther|TestAProgramThatIsMissingIsToldAsWithoutLeaveUnitBy)$' ./proc/ > "$out" 2>&1 || status=$?
cat "$out"
passed=$(awk '/^[[:space:]]*--- PASS/ { n++ } END { print n + 0 }' "$out")
echo "leave unit: $passed passed, exit $status" >> "$GITHUB_STEP_SUMMARY"
if [ "$status" -ne 0 ] || [ "$passed" -ne 3 ] || grep -qE '^\s*--- (FAIL|SKIP)' "$out"; then
  exit 1
fi
