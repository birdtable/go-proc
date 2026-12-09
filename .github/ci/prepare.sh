#!/usr/bin/env bash
# What a test job needs before go test, run by go-lib.yml's prepare setting and by test.yml's hunt.
set -euo pipefail

# Ubuntu's runners keep an unprivileged account from mapping itself in a new user namespace
# (AppArmor's restrict_unprivileged_userns), which the Linux tests of proc that start a child in a
# user namespace of its own need, as a stock Linux allows. This lifts that rule on the runner alone;
# the tests still run as the runner's own account, with no root.
if [ "${RUNNER_OS:-}" = Linux ]; then
  sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0
fi

# internal/contract's tests compare the tree with its last tag, and refuse a shallow clone.
if [ "$(git rev-parse --is-shallow-repository)" = true ]; then
  git fetch --quiet --unshallow --tags origin
fi
