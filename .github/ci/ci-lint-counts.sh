# Task ci-lint-counts's shell, kept out of Taskfile.yml, whose lint refuses it.
set -eo pipefail
bin=$(CGO_ENABLED=0 go tool -modfile=tools/golangci-lint.mod -n golangci-lint)
for goos in linux darwin windows; do
  code=0
  GOOS=$goos "$bin" run --allow-parallel-runners --timeout 20m \
    --output.json.path="$RUNNER_TEMP/lint-$goos.json" --output.text.path=stdout ./... || code=$?
  echo "golangci-lint for $goos ended $code"
  if [ "$code" -gt 1 ]; then echo "golangci-lint for $goos could not run"; exit 1; fi
done
{
  echo "### golangci-lint, by linter (a finding on several systems counts once)"
  echo
  echo "| linter | findings |"
  echo "| --- | --- |"
  jq -s -r '[.[].Issues[]] | unique_by([.FromLinter, .Pos.Filename, .Pos.Line, .Pos.Column, .Text])
    | group_by(.FromLinter) | map({l: .[0].FromLinter, n: length}) | sort_by(-.n, .l)[]
    | "| \(.l) | \(.n) |"' "$RUNNER_TEMP"/lint-*.json
  echo "| all | $(jq -s '[.[].Issues[]] | unique_by([.FromLinter, .Pos.Filename, .Pos.Line, .Pos.Column, .Text]) | length' "$RUNNER_TEMP"/lint-*.json) |"
} | tee -a "$GITHUB_STEP_SUMMARY"
