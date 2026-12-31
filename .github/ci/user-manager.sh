#!/usr/bin/env bash
# Starts the runner's account a systemd user manager, which proc's live rows of Detached.LeaveUnitBy
# ask for a scope: a hosted runner's account has no login session, so none runs for it. The start
# returns once the manager is ready. Run by prepare.sh, for test.yml's hunt, and by ci-live-8.sh.
set -euo pipefail
sudo loginctl enable-linger "$(id -un)"
sudo systemctl start "user@$(id -u).service"
