# evals

A report-only evaluation engine. This first slice sends explicitly selected text files to two independent reviewers through [acpx](https://github.com/openclaw/acpx). Codex reviews architecture and Claude Code reviews reliability. Each receives the same numbered source. The engine checks citations, emits Markdown and accounts for usage. It does not apply changes or create tickets.

## Run locally

Use Go 1.27+, Node 22.13+ and credentials already configured for the [Codex](https://github.com/openclaw/acpx/blob/main/agents/Codex.md) and [Claude](https://github.com/openclaw/acpx/blob/main/agents/Claude.md) ACP adapters. Run from the project root.

```sh
npm ci --ignore-scripts
go build .
./evals testdata/broken.txt
./evals -profile profiles/loco/review.md testdata/broken.txt
```

The intentionally broken example should flag success despite a failed required check. Live runs consume provider usage. Review only files you are allowed to send to **both** providers. Keep the combined text and optional profile below 128 KiB. The program never needs a repository token.

For a different working directory, supply an absolute path to the installed binary with `-acpx` and pass local paths to the inputs. Use explicit trusted file paths. Do not include secrets. The public Loco profile contains review goals only. Keep deployment data, benchmarks with sensitive inputs, real reports and provider logs private.

Each process runs from an empty temporary directory with ACP filesystem and terminal capabilities disabled, tool requests denied and source supplied on stdin. Those flags do not sandbox the provider executable or inherited configuration. Use a separate restricted account or container if the input or agent configuration is untrusted. ACP adapters may retain logs according to local settings.

## Evaluate evals

```sh
go vet ./...
go test -race ./...
mkdir -p reports
./evals -profile self.md *.go > reports/self.md
```

The CI workflow runs the offline checks on pull requests and main. Live self-review is explicit so an incoming pull request cannot trigger paid reviews or inherit provider credentials. Repeat it on trusted revisions. Preserve known failures as behavioral tests, including cases where a bad reviewer response would hide an issue. A citation establishes that source text exists. A person or independent experiment still has to verify the claim.

## Read the report

An exit status of zero means both submissions passed validation, even if the report lists issues. A failed provider, malformed response or unsupported citation makes the run partial and returns nonzero. Use `-retry` to opt into one additional attempt per failed reviewer. A failed attempt remains in the usage table. Providers can independently report the same defect.

The footer separates fresh input, cached reads, cache writes and output per model, reviewer and attempt. It uses terminal ACP counters, including auxiliary models when reported. Reasoning is part of output. An incomplete model breakdown falls back to the aggregate if available. Missing counters or costs remain unknown.

Use `-rates private-rates.json` to supply your own prices in USD per million tokens. Keys must match reported model IDs. Example with **fictional** prices:

```json
{"example-model":{"input":2,"read":0.2,"write":2.5,"output":10}}
```

Provider cost and rate-card estimates describe overlapping usage. Neither is proof of a subscription charge. A subtotal shows how many attempts or model rows supplied the necessary data. Amounts do not include infrastructure or work outside this run.

## Scope

This prototype evaluates the supplied files. Automatic repository discovery, persistent review history, cross-repository analysis, experiment management and independent verification of conclusions are future work.

MIT licensed.
