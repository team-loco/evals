# evals

A report-only CLI for evaluating software design and testing strategy. It reads selected files or committed Git trees and sends bounded groups to Codex and Claude Code through [acpx](https://github.com/openclaw/acpx). It checks citations, reports issues and counts provider usage. It does not run the target’s tests, build or linters, apply fixes or create tickets.

## Run locally

Use Go 1.27+, Node 22.13+ and credentials already configured for the [Codex](https://github.com/openclaw/acpx/blob/main/agents/Codex.md) and [Claude](https://github.com/openclaw/acpx/blob/main/agents/Claude.md) ACP adapters. Run from the project root.

```sh
npm ci --ignore-scripts
go build .
./evals testdata/broken.txt
./evals -profile profiles/loco/review.md testdata/broken.txt
```

The intentionally broken example should flag success despite a failed required check. Live runs consume provider usage. Review only files you are allowed to send to **both** providers. Explicit input files together and the optional profile separately have a 128 KiB limit each. The program never needs a repository token.

For a different working directory, supply an absolute path to the installed binary with `-acpx` and pass local paths to the inputs. Use explicit trusted file paths. Do not include secrets. The public Loco profile contains review goals only. Keep deployment data, benchmarks with sensitive inputs, real reports and provider logs private.

Each process runs from an empty temporary directory with ACP filesystem and terminal capabilities disabled, tool requests denied and source supplied on stdin. Those flags do not sandbox the provider executable or inherited configuration. Use a separate restricted account or container if the input or agent configuration is untrusted. ACP adapters may retain logs according to local settings.

## Plan before spending tokens

```sh
./evals -plan ../first-repo ../second-repo
./evals -batch -max-calls 4 ../first-repo ../second-repo
./evals -plan ../first-repo ../second-repo
```

Use trusted Git roots with distinct directory names. Directories read **committed HEAD** only. Explicit local files read the working copy. The plan lists revisions, included and excluded paths, gaps, reviewers and the maximum provider calls without fetching research or invoking models. Check the paths before a live run. File filtering is not secret detection. Committed configuration and documentation can contain sensitive data.

The engine groups tracked sources under their nearest recognized manifest, including hidden and nested modules. Groups above 128 KiB split into separate prompts with a cross-group coverage warning. A single oversized file, binary masquerading as text or separate Git submodule is a gap. Symlinks and unsupported file types are excluded and listed. Supply submodule roots separately. Results describe only the analyzed portion of the software.

### Review assignments

- Codex and Claude examine architecture and reliability independently.
- Groups with test, mock or CI candidates also get a test fidelity review and a testing strategy review. Reviewers look for regressions that could survive green CI, weak assertions, fake-only tests, redundant checks, flakiness and misplaced testing costs.
- Each repository gets a separate CI scope review comparing workflow contents with the module inventory, including groups with no apparent tests. The generated `@inventory/` source uses filename heuristics. It cannot prove that an indirectly selected job ran.

### Incremental runs

The default limit is 12 reviewer calls with at most four in flight. The engine refuses a larger plan before dispatch. With `-batch` it instead processes what fits and marks unfinished work partial. Repeat the same invocation to advance. With `-retry` reserve two calls per uncached task. Repeated failures can require intervention before later tasks run. This is a call cap, not a token or currency cap.

Successful submissions are stored separately under the user cache directory in `team-loco/evals`. Choose a trusted private directory with `-cache`. Reports and evidence may contain private code excerpts. The engine rebuilds the deterministic inventory locally, hashes numbered content and review instructions, and revalidates cached citations. On a warm run, only changed or expired assignments consume provider calls. Failed submissions are never written. A reverted input can reuse its earlier valid result.

The review lifetime defaults to 30 days. Use `-ttl 24h` to shorten it, `-refresh` to replace results on success or `-epoch name` to distinguish model versions, deployment assumptions or a new review policy. Changes to an adapter in place or a provider’s default model are not discovered automatically. Cache matches describe the supplied context only. There is no transitive semantic dependency analysis yet.

### Public framework evidence

```sh
./evals -fetch-research -research microsoft/playwright,testcontainers/testcontainers-go
./evals -research microsoft/playwright,testcontainers/testcontainers-go -plan .
./evals -research microsoft/playwright,testcontainers/testcontainers-go -batch .
```

Select up to six **public** GitHub projects yourself. The engine retrieves repository metadata and the latest published release with up to 3,000 characters of notes via unauthenticated HTTPS. Requests contain the selected names, never source text. A missing release is allowed. Other retrieval failures stop the run. The offline plan requires already cached references.

Evidence expires after seven days by default. Adjust `-research-ttl` or refresh with `-fetch-research`. A normal review fetches missing or expired references. Identical refreshed evidence preserves review hits. A change in the supplied metadata or release notes invalidates all prompts using it. Reviewers consider relevance and migration costs across roles. A GitHub release does not establish market adoption or industry consensus. There is no autonomous web search or independent validation of research claims.

## Evaluate evals

```sh
go vet ./...
go test -race ./...
mkdir -p reports
./evals -profile self.md *.go > reports/self.md
```

The CI workflow runs the offline checks on pull requests and main. Live self-review is explicit so an incoming pull request cannot trigger paid reviews or inherit provider credentials. Repeat it on trusted revisions. Preserve known failures as behavioral tests, including cases where a bad reviewer response would hide an issue. A citation establishes that source text exists. A person or independent experiment still has to verify the claim.

## Read the report

An exit status of zero means all scheduled submissions passed source validation and no required work was left incomplete, even if the report lists issues. A failed provider, malformed response or unsupported citation makes the run partial and returns nonzero. Use `-retry` to opt into one additional attempt per failed reviewer. A failed attempt remains in the usage table. Providers can independently report the same defect.

The footer separates fresh input, cached reads, cache writes and output per model, reviewer and attempt. It uses terminal ACP counters, including auxiliary models when reported. Reasoning is part of output. An incomplete model breakdown falls back to the aggregate if available. Missing counters or costs remain unknown.

Use `-rates private-rates.json` to supply your own prices in USD per million tokens. Keys must match reported model IDs. Example with **fictional** prices:

```json
{"example-model":{"input":2,"read":0.2,"write":2.5,"output":10}}
```

Provider cost and rate-card estimates describe overlapping usage. Neither is proof of a subscription charge. A subtotal shows how many attempts or model rows supplied the necessary data. Amounts do not include infrastructure or work outside this run.

## Scope

This version supports incremental review of several repositories in one invocation. Cross-repository architecture mapping, historical finding lifecycles, experiment management and independent verification of conclusions remain future work.

MIT licensed.
