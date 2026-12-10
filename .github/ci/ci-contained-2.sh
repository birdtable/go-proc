# Task ci-contained's shell, kept out of Taskfile.yml, whose lint refuses it.
set -eo pipefail
out="$RUNNER_TEMP/contained.log"
status=0
# The log is the runner account's file, so the redirect is meant to be outside sudo.
# shellcheck disable=SC2024
sudo systemd-run --quiet --wait --pipe --collect \
  --uid="$(id -u)" --gid="$(id -g)" \
  -p Delegate=yes -p DelegateSubgroup=app \
  -p WorkingDirectory="$PWD/proc" \
  --setenv=HOME="$HOME" --setenv=PATH="$PATH" --setenv=TMPDIR="$RUNNER_TEMP" \
  "$RUNNER_TEMP/proc.test" -test.v -test.count=1 -test.run 'Contained|Shim' > "$out" 2>&1 || status=$?
cat "$out"
passed=$(grep -cE '^\s*--- PASS' "$out" || true)
failed=$(grep -cE '^\s*--- FAIL' "$out" || true)
skipped=$(grep -cE '^\s*--- SKIP' "$out" || true)
refused=$(grep -c 'no cgroup is delegated here' "$out" || true)
line="contained: $passed passed, $failed failed, $skipped skipped, $refused proved only the refusal"
echo "$line"
echo "$line" >> "$GITHUB_STEP_SUMMARY"
if [ "$status" -ne 0 ] || [ "$failed" -ne 0 ] || [ "$skipped" -ne 0 ] || [ "$refused" -ne 0 ] || [ "$passed" -eq 0 ]; then
  exit 1
fi
