#!/usr/bin/env bash
# Use the real evaluator and controlled local adapters. Never touch a user login.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
root="$tmp/build1"
trap 'rm -rf "$tmp"' EXIT
bin="$root/node_modules/.bin"
mkdir -p "$bin" "$root/worker"
cp worker/run.sh "$root/worker/"
cp package-lock.json evals "$root/"
ln -s "$root" "$tmp/current"
cd "$root"
export OPENAI_API_KEY=unexpected ANTHROPIC_API_KEY=unexpected
cat >"$bin/codex" <<'SCRIPT'
#!/bin/sh
echo 'Logged in using ChatGPT'
SCRIPT
cat >"$bin/claude" <<'SCRIPT'
#!/bin/sh
echo '{"loggedIn":true,"authMethod":"apiKey","apiProvider":"firstParty","subscriptionType":"max"}'
SCRIPT
cat >"$bin/acpx" <<'SCRIPT'
#!/bin/sh
if [ "$1" = config ]; then
  echo '{"agents":{},"authMethods":[]}'
  exit
fi
base=$(dirname "$0")
touch "$base/called"
if [ -n "$OPENAI_API_KEY$ANTHROPIC_API_KEY" ];then touch "$base/leaked";exit 2;fi
cat >/dev/null
echo '{"params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"text":"{\"findings\":[]}"}}}}'
echo '{"result":{"stopReason":"end_turn","usage":{"totalTokens":0,"inputTokens":0,"outputTokens":0}}}'
SCRIPT
chmod +x "$bin/"*
state="$tmp/private runs"
if bash "$tmp/current/worker/run.sh" "$state"; then exit 1; fi
test ! -e "$bin/called"
sed 's/apiKey/claude.ai/' "$bin/claude" >"$root/login"
cat "$root/login" >"$bin/claude"
bash "$tmp/current/worker/run.sh" "$state" check
test ! -e "$bin/called"
# Empty results miss both seeded defects. Preserve that partial run and compare on replay.
if bash "$tmp/current/worker/run.sh" "$state"; then exit 1; fi
test -f "$bin/called"
test ! -e "$bin/leaked"
jq -e '.partial and (.attempts | length > 0) and ([.gaps[]|select(contains("counterexample=false"))]|length==2)' "$state/latest.json"
rm "$bin/called"
cp -R "$root" "$tmp/build2"
ln -sfn "$tmp/build2" "$tmp/current"
bin="$tmp/current/node_modules/.bin"
if bash "$tmp/current/worker/run.sh" "$state"; then exit 1; fi
test ! -e "$bin/called"
jq -e '.partial and .baseline and .reused>0 and (.attempts|length)==0' "$state/latest.json"
echo >>"$tmp/current/package-lock.json"
if bash "$tmp/current/worker/run.sh" "$state"; then exit 1; fi
test -f "$bin/called"
jq -e '.reused==0 and (.attempts|length)>0' "$state/latest.json"
