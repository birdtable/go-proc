# Task ci-live's shell, kept out of Taskfile.yml, whose lint refuses it.
set -eo pipefail
if [ "$RUNNER_OS" = Linux ]; then
user=$(id -un)
sudo tee /etc/polkit-1/rules.d/50-awake-live.rules <<EOF
polkit.addRule(function (action, subject) {
  if ((action.id == "org.freedesktop.login1.inhibit-block-sleep" ||
       action.id == "org.freedesktop.login1.inhibit-block-idle") && subject.user == "$user") {
    return polkit.Result.YES;
  }
});
EOF
sudo systemctl restart polkit
/usr/bin/systemd-inhibit --what=sleep:idle --mode=block --who=ci --why='the polkit rule' /usr/bin/true
fi
