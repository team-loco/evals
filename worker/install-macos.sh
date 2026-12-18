#!/usr/bin/env bash
# Deploy a reviewed build. The scheduled task never pulls or executes remote changes.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
label=build.loco.evals.self
domain=gui/$(id -u)
root="$HOME/Library/Application Support/team-loco/evals/worker"
plist="$HOME/Library/LaunchAgents/$label.plist"
mkdir -p "$root" "$HOME/Library/LaunchAgents"
release=$(mktemp -d "$root/build-XXXXXXXX")
mkdir "$release/worker"
cp worker/run.sh "$release/worker/"
cp package.json package-lock.json viewer.html "$release/"
npm ci --prefix "$release" --ignore-scripts --no-audit --no-fund
go build -o "$release/evals" .
bin="$(dirname "$(command -v node)")":$(dirname "$(command -v claude)"):$(dirname "$(command -v jq)"):/usr/bin:/bin:/usr/sbin:/sbin
state="$root/runs"
PATH="$bin" /bin/bash "$release/worker/run.sh" "$state" check

file="$release/job.plist"
plutil -create xml1 "$file"
plutil -insert Label -string "$label" "$file"
plutil -insert ProgramArguments -json '[]' "$file"
for arg in "$state" "$root/current/worker/run.sh" /bin/bash; do
  plutil -insert ProgramArguments.0 -string "$arg" "$file"
done
plutil -insert EnvironmentVariables -json '{}' "$file"
plutil -insert EnvironmentVariables.PATH -string "$bin" "$file"
plutil -insert StartCalendarInterval -json '{"Weekday":1,"Hour":5,"Minute":17}' "$file"
plutil -insert StandardOutPath -string "$root/launch.log" "$file"
plutil -insert StandardErrorPath -string "$root/launch.log" "$file"
plutil -lint "$file"
if previous=$(launchctl print "$domain/$label" 2>/dev/null); then
  if grep -q 'state = running' <<<"$previous"; then
    echo "Self-review is running. Wait for it to finish before upgrading." >&2
    exit 1
  fi
  launchctl bootout "$domain/$label"
fi
ln -sfn "$release" "$root/current"
install -m 600 "$file" "$plist"
launchctl bootstrap "$domain" "$plist"
