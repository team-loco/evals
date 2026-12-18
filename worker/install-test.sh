#!/usr/bin/env bash
# Exercise the installer in a disposable home. No real scheduler, npm or logins.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export HOME="$tmp/home" PATH="$tmp/bin:$PATH"
mkdir -p "$tmp/bin" "$tmp/src/worker"
cp worker/install-macos.sh "$tmp/src/worker/"
cd "$tmp/src"
touch viewer.html package.json package-lock.json
echo 'test ! -e "$HOME/block-preflight"' >worker/run.sh
cat >"$tmp/bin/npm" <<'SCRIPT'
#!/bin/bash
set -eu
while [[ $1 != --prefix ]]; do shift; done
mkdir "$2/node_modules"
touch "$2/node_modules/adapter"
SCRIPT
cat >"$tmp/bin/plutil" <<'SCRIPT'
#!/bin/bash
if [[ $1 == -create ]];then echo "$3" >"$3";fi
SCRIPT
cat >"$tmp/bin/launchctl" <<'SCRIPT'
#!/bin/bash
case "$1" in
 print) test -e "$HOME/registered" ;;
 bootout) rm "$HOME/registered" ;;
 bootstrap)
 if [[ -f "$HOME/reject" ]];then rm "$HOME/reject";exit 1;fi
 cp "$3" "$HOME/registered" ;;
esac
SCRIPT
for tool in go node claude jq;do echo '#!/bin/sh' >"$tmp/bin/$tool";done
chmod +x "$tmp/bin/"*
root="$HOME/Library/Application Support/team-loco/evals/worker"
bash worker/install-macos.sh
first=$(readlink "$root/current")
mkdir "$root/runs" "$root/build-external"
touch "$root/runs/report.json" "$root/build-external/keep"
for failure in block-preflight reject;do
  touch "$HOME/$failure"
  if bash worker/install-macos.sh;then exit 1;fi
  rm -f "$HOME/$failure"
  test "$(readlink "$root/current")" = "$first"
  cmp "$first/job.plist" "$HOME/registered"
  cmp "$first/job.plist" "$HOME/Library/LaunchAgents/build.loco.evals.self.plist"
  test "$(find "$root" -type d -name 'build-*' | wc -l)" -eq 2
  test -f "$first/node_modules/adapter"
  test "$(find "$root" -name adapter | wc -l)" -eq 1
done
bash worker/install-macos.sh
test "$(readlink "$root/current")" != "$first"
test ! -e "$first"
cmp "$root/current/job.plist" "$HOME/registered"
test -f "$root/current/node_modules/adapter"
test -f "$root/runs/report.json"
test -f "$root/build-external/keep"
