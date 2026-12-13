# go-lib's leg-script for macos-latest: package memory's tests as an x86_64 program under Rosetta,
# run once in that runner's first os leg, after the suite is green. It runs from the repository's root.
set -eo pipefail
cd memory
out="$RUNNER_TEMP/rosetta.log"
export GOARCH=amd64
translated=$(arch -x86_64 /usr/sbin/sysctl -n sysctl.proc_translated)
echo "an x86_64 program here runs translated: $translated"
go env GOARCH
status=0
go test -count=1 -v . > "$out" 2>&1 || status=$?
cat "$out"
passed=$(grep -cE '^\s*--- PASS' "$out" || true)
failed=$(grep -cE '^\s*--- FAIL' "$out" || true)
skipped=$(grep -cE '^\s*--- SKIP' "$out" || true)
line="rosetta: $passed passed, $failed failed, $skipped skipped, translated $translated"
echo "$line"
echo "$line" >> "$GITHUB_STEP_SUMMARY"
if [ "$translated" != 1 ] || [ "$status" -ne 0 ] || [ "$failed" -ne 0 ] || [ "$skipped" -ne 0 ] || [ "$passed" -eq 0 ]; then
  exit 1
fi
