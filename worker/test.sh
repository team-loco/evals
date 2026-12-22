#!/usr/bin/env bash
# Use the real evaluator and controlled local adapters. Never touch a user login.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
export HOME="$tmp/home"
mkdir -p "$HOME"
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
model=default
while [ "$#" -gt 0 ]; do
 if [ "$1" = --model ];then model=$2; [ "$3" = codex ] || exit 3; break;fi
 shift
done
if [ -e "$base/wrong-model" ];then model=wrong;fi
prompt=$(cat)
if [ "$model" != default ];then prompt="$prompt Evaluate every input combination";fi
case "$prompt" in
 "Review the two independent examples"*"Evaluate every input combination"*) issue="checks=10 actual=1 required=0 Mixed checks publish." ;;
 "Act as an independent challenger"*"Mixed checks publish."*) issue="SUPPORTED One passing check allows publication." ;;
 *) issue="" ;;
esac
jq -cn --arg issue "$issue" '
  (if $issue=="" then [] else [{file:"example-A",line:2,quote:"any(checks)",severity:"P1",issue:$issue}] end) as $claims |
  {params:{update:{sessionUpdate:"agent_message_chunk",content:{text:({findings:$claims}|tojson)}}}}'
jq -cn --arg model "$model" '
 {totalTokens:10,inputTokens:9,outputTokens:1} as $usage |
 {result:{stopReason:"end_turn",usage:$usage,_meta:{quota:{model_usage:[{model:$model,token_count:$usage}]}}}}'
SCRIPT
chmod +x "$bin/"*
native="$root/node_modules/@anthropic-ai/claude-agent-sdk-$(node -p 'process.platform+"-"+process.arch')"
mkdir -p "$native"
mv "$bin/claude" "$native/claude"
state="$tmp/private runs"
if bash "$tmp/current/worker/run.sh" "$state"; then exit 1; fi
test ! -e "$bin/called"
sed 's/apiKey/claude.ai/' "$native/claude" >"$root/login"
cat "$root/login" >"$native/claude"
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
# The control-specific prompt earns a passing result only after both
# independent challenges. Unaffected source reviews must stay cached.
bash "$tmp/current/worker/run.sh" "$state"
test -e "$bin/called"
jq -e '(.partial|not) and .baseline and .reused>0 and (.attempts|length)==4 and
  all(.attempts[]; .Role|endswith("(release controls)")) and
  ([.coverage[]|select(contains("counterexample=true"))]|length==2)' "$state/latest.json"
rm "$bin/called"
bash "$tmp/current/worker/run.sh" "$state"
test ! -e "$bin/called"
jq -e '(.partial|not) and (.attempts|length)==0' "$state/latest.json"
echo >>"$tmp/current/package-lock.json"
bash "$tmp/current/worker/run.sh" "$state"
test -f "$bin/called"
jq -e '.reused==0 and (.attempts|length)>0' "$state/latest.json"

# Switch an existing ledger to two Codex models. Neither the old provider
# checks nor any old answer may satisfy the new assignments.
rm "$tmp/current/node_modules/@anthropic-ai/claude-agent-sdk-$(node -p 'process.platform+"-"+process.arch')/claude"
mkdir -p "$HOME/.config/team-loco/evals"
routing="$HOME/.config/team-loco/evals/codex.json"
echo '{"primary":"top","secondary":"second"}' > "$routing"
bash "$tmp/current/worker/run.sh" "$state"
jq -e '.reused==0 and (.attempts|length)>0 and all(.attempts[]; .Provider=="codex" and (.Models|keys)==[.requestedModel]) and
  (.findings|length)==2 and all(.findings[]; (.reviewer|split(" / ")[0]) != (.challenge.reviewer|split(" / ")[0]))' "$state/latest.json"
rm "$bin/called"
echo '{"primary":"top","secondary":"top"}' > "$routing"
if bash "$tmp/current/worker/run.sh" "$state"; then exit 1; fi
test ! -e "$bin/called"
echo '{"primary":"unattributed","secondary":"second"}' > "$routing"
if bash "$tmp/current/worker/run.sh" "$state"; then exit 1; fi
test ! -e "$bin/called"

# A provider returning the wrong model cannot populate the cache.
echo '{"primary":"unexpected","secondary":"second"}' > "$routing"
touch "$bin/wrong-model"
if bash "$tmp/current/worker/run.sh" "$state"; then exit 1; fi
jq -e '.partial and any(.attempts[]; .Error|contains("did not confirm requested model"))' "$state/latest.json"
rm "$bin/wrong-model"
bash "$tmp/current/worker/run.sh" "$state"
jq -e '(.partial|not) and .reused>0 and any(.attempts[]; .requestedModel=="unexpected") and
  all(.attempts[]; .requestedModel=="unexpected" or (.Role|endswith("(release controls)")))' "$state/latest.json"
rm "$routing"
if ./evals -require-codex -self -plan; then exit 1; fi

# A two-call budget defers independent challenges. Replaying must make
# progress, rather than invalidating both correct answers on every pass.
echo '{"primary":"top","secondary":"second"}' > "$routing"
unset OPENAI_API_KEY ANTHROPIC_API_KEY
for i in 1 2 3 4 5 6; do
  if ./evals -self -batch -max-calls 2 -acpx "$bin/acpx" -cache "$tmp/tiny" -out "$tmp/$i.json" > /dev/null;then break;fi
done
jq -e '(.partial|not) and (.findings|length)==2 and all(.findings[]; .challenge.issue|startswith("SUPPORTED "))' "$tmp/$i.json"
