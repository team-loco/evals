#!/usr/bin/env bash
# One foreground run. The machine's scheduler owns timing and serialization.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
state=${1:?pass an absolute path to a private state directory}
[[ $state == /* ]] || exit 2
mode=${2:-run}
[[ $mode == run || $mode == check ]] || exit 2
mkdir -p "$state"
run=$(mktemp -d "$state/$(date -u +%Y%m%dT%H%M%SZ)-XXXXXXXX")
echo "$run"
exec >"$run/worker.log" 2>&1
trap 'echo "$?" >"$run/exit-code"' EXIT

# Do not inherit API keys, cloud credentials or provider overrides from the caller.
clean=(env -i HOME="$HOME" USER="$(id -un)" PATH="$PWD/node_modules/.bin:$PATH" TMPDIR="${TMPDIR:-/tmp}" LANG=C)
if ! "${clean[@]}" codex login status 2>&1 | grep -q 'Logged in using ChatGPT'; then
  echo "ChatGPT login required. Run codex login on this machine."
  exit 1
fi
# Preflight the same pinned native CLI shipped with the adapter.
claude="node_modules/@anthropic-ai/claude-agent-sdk-$(node -p 'process.platform+"-"+process.arch')/claude"
args=(-self)
if [[ -e "$HOME/.config/team-loco/evals/codex.json" ]]; then
  # If the policy disappears after preflight, never fall back to an unchecked provider.
  args+=(-require-codex)
elif ! "${clean[@]}" "$claude" auth status | jq -e '.loggedIn and .authMethod=="claude.ai" and .apiProvider=="firstParty" and (.subscriptionType=="max" or .subscriptionType=="pro")' >/dev/null; then
  echo "Claude subscription login required. Run claude auth login on this machine."
  exit 1
fi
if ! "${clean[@]}" node_modules/.bin/acpx config show | jq -e '.agents == {} and .authMethods == []' >/dev/null; then
  echo "Expected default acpx adapters and no configured authentication overrides."
  exit 1
fi
# Keep the logical install path stable across staged upgrades. Include the
# adapter lockfile in cache identity so dependency changes force fresh work.
lock=$(shasum -a 256 package-lock.json)
args+=(-cache "$state/cache" -acpx "$PWD/node_modules/.bin/acpx" -epoch "${lock%% *}" -retry -max-calls 24)
if [[ $mode == check ]]; then
  "${clean[@]}" ./evals "${args[@]}" -plan
  exit 0
fi
if [[ -f "$state/latest.json" ]]; then
  args+=(-baseline "$state/latest.json")
fi
status=0
"${clean[@]}" ./evals "${args[@]}" -out "$run/report.json" >"$run/report.md" || status=$?
# Keep even incomplete reports visible. A failed preflight never replaces the last report.
jq -e '.version == 1 and (.findings | type == "array")' "$run/report.json" >/dev/null
ln -s "$run/report.json" "$run/latest.json"
mv -f "$run/latest.json" "$state/latest.json"
jq '{partial,usage,gaps,controls:[.coverage[] | select(contains("controls:"))]}' "$run/report.json"
if ! jq -e 'all(.findings[]; .group != "evaluator" or (.severity != "P0" and .severity != "P1"))' "$run/report.json" >/dev/null; then
  echo "Evaluator P0/P1 needs review. Check the independent verdicts."
  exit 1
fi
exit "$status"
