# Task ci-contained's shell, kept out of Taskfile.yml, whose lint refuses it.
set -eo pipefail
go test -c -race -o "$RUNNER_TEMP/proc.test" ./proc/
