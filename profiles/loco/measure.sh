#!/usr/bin/env bash
# Opt-in experiment for trusted local sources. No external database connection.
set -euo pipefail
umask 077
cd "$(dirname "$0")/../.."
mkdir -p reports
out=$(mktemp -d "$PWD/reports/trial-XXXXXXXX")
echo "$out"
scratch=$(mktemp -d /tmp/evals-fixture-XXXXXXXX)
trap 'rm -rf "$scratch"' EXIT
dir="$scratch/data"
mkdir "$dir"
git clone -q --local --shared ../core "$scratch/core"
rev=$(git -C "$scratch/core" rev-parse HEAD)
config=profiles/loco/system.json
./evals -config "$config" -plan "$scratch/core" ../fleet >"$out/plan"
line=$(awk '/^-- name: LockEventStreamCounter /{getline; print NR}' "$scratch/core/api/queries/events.sql")
source="core/api/queries/events.sql:$line"
hash=$(awk -v source="$source" '$1=="lock" && $3==source{print $NF}' "$out/plan")
[[ $hash =~ ^[0-9a-f]{64}$ ]] || { echo "No unique lock at $source" >&2; exit 1; }
for file in "$scratch"/core/api/migrations/*.sql; do
  sed '/^-- +goose Down/,$d' "$file"
  echo
done >"$dir/schema.sql"
img=$(awk '/image: ghcr.io\/cloudnative-pg\/postgresql/{print $2;exit}' "$scratch/core/charts/loco-control-plane/values.yaml")
[[ $img =~ @sha256:[0-9a-f]{64}$ ]] || exit 1
arch=$(docker image inspect --format '{{.Architecture}}' "$img")
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go -C "$scratch/core/api" build -o "$dir/probe" "$PWD/profiles/loco/probe.go"
chmod 755 "$dir" "$dir/probe"
chmod 644 "$dir/schema.sql"
for i in 1 2 3; do
  docker run --pull=never --rm --network none --memory 768m --cpus 2 \
    --mount "type=bind,src=$dir,dst=/data,readonly" "$img" timeout 60 bash -ec '
    cd /tmp
    initdb -D /tmp/db -A trust --no-locale -E UTF8 >/dev/null
    pg_ctl -D /tmp/db -o "-c listen_addresses= -k /tmp" -l /tmp/log -w start >&2
    psql -X -h /tmp -q -v ON_ERROR_STOP=1 -f /data/schema.sql >/dev/null
    /data/probe' >>"$out/series" 2>"$out/$i.log" || { cat "$out/$i.log" >&2; exit 1; }
done
jq -s --arg source "$source" --arg digest "$hash" --arg revision "$rev" --slurpfile base "$config" '
 if length!=3 or any(.[]; (.baseline|length)!=1000 or (.unrelated|length)!=1000 or (.recovered|length)!=1000 or (.acquire|length)!=1000) then error("missing series") else . end |
 $base[0]+{lockTrials:[{source:$source,revision:$revision,digest:$digest,invariant:"Unique stream positions for 502 seeded events",
 protocol:("Core "+$revision+". Three isolated databases. First publisher reads the counter with or without a lock. Second publisher uses the normal path. Separate pool probe with one waiting publisher and 1000 serial empty organization counts per phase per DB. Wait is a lower bound before release. Illustrative 1 ms budget."),
 withViolations:map(.with)|add, withoutViolations:map(.without)|add,waiters:1,pool:.[0].pool,timeouts:0,limitMS:1,
 lockWaitMS:map(.wait),baselineMS:map(.baseline[]),acquireMS:map(.acquire[]),unrelatedMS:map(.unrelated[]),recoveredMS:map(.recovered[])}]}' "$out/series" >"$out/config.json"
./evals -cache "$out" -profile profiles/loco/review.md -config "$out/config.json" -batch -max-calls 0 -out "$out/report.json" "$scratch/core" ../fleet >"$out/result.log" 2>&1 || grep -q 'partial evaluation' "$out/result.log"
jq -e '.usage.tokens==0 and .partial and (.experiments|length)==1' "$out/report.json" >/dev/null
