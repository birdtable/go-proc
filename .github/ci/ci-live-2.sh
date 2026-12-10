# Task ci-live's shell, kept out of Taskfile.yml, whose lint refuses it.
set -eo pipefail
cd service
out="$RUNNER_TEMP/system.log"
bin="$RUNNER_TEMP/service.test"
as=sudo
if [ "$RUNNER_OS" = Windows ]; then bin="$bin.exe"; as=; fi
go test -c -tags live -o "$bin" .
status=0
$as "$bin" -test.run '^TestAMadeUpSystemUnitRunsAsTheIdentityItsBodyNames$' -test.count=1 -test.v > "$out" 2>&1 || status=$?
cat "$out"
passed=$(grep -cE '^\s*--- PASS' "$out" || true)
echo "system: $passed passed, exit $status" >> "$GITHUB_STEP_SUMMARY"
if [ "$status" -ne 0 ] || [ "$passed" -ne 1 ] || grep -qE '^\s*--- (FAIL|SKIP)' "$out"; then
  exit 1
fi
