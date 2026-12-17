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

## Review a whole system

```sh
./evals -system -plan ../service ../client
./evals -system -batch -max-calls 8 -out reports/run-1.json ../service ../client
./evals -system -batch -max-calls 8 -baseline reports/run-1.json -out reports/run-2.json ../service ../client
```

A system run keeps the ordinary reviewers and adds local specialists, comparisons across modules, a whole-system review and independent challenges. Each review is a separate session. The default file review remains useful for smaller jobs. The engine is report-only.

```mermaid
flowchart TD
  A[Git snapshots and selected files] --> B[Inventory and module map]
  B --> C[Local specialists]
  B --> D[Package boundaries]
  B --> E[Whole system]
  F[Declared journeys and measurements] --> G[Journey and experiment reviews]
  F --> E
  C & D & E & G --> H[Cache and bounded worker queue]
  I[Optional public research] --> H
  H --> J[Validate citations]
  J --> K[Other provider challenges each claim]
  K --> L[Validate verdict and citation]
  L --> M[JSON and Markdown]
  N[Previous JSON] --> M
  M --> O[Offline browser viewer]
```

### What each pass can see

- Local reviewers question trust boundaries, ownership, duplication and complexity. Web, SQL and deployment files trigger reviews of loading costs, index tradeoffs, failure domains and replaceability. Security review is a defensive design assessment. The engine has no penetration-testing runner.
- The module map resolves Go import paths against local module names and npm dependency declarations against local package names. These are possible dependencies. Build tags, replacements, workspace resolution, runtime traffic and network edges are outside this inference. A boundary review pairs callers with implementation files or both npm manifests. Large packages split with explicit uncertainty. Other languages still receive local reviews.
- Whole-system reviewers see the compact module map and declared journeys. Use named journeys to put the actual sources of a cross-repository decision in one context. Missing selectors stop the run. Oversized journeys produce gaps.
- A challenger from the other provider gets the original sources and a claim. It must cite evidence for a supported, disputed or uncertain verdict. The original claim survives disagreement, failure or exhausted budget. A second opinion is still a model judgment. Reviewers can report the same issue independently.

The offline plan counts initial assignments. The number of challenges depends on returned findings. They use the same remaining call budget, including retries. When it runs out, review stays partial. Repeat with the same inputs, cache and a **new** output filename. Use `-batch` on large runs. Totals describe the current invocation, including failed attempts. Cache hits incur no new calls.

### Declare connections and measurements

Use `-config system.json` to enable system review. An example for two hypothetical checkouts follows. The numbers are synthetic.

```json
{
  "flows": {
    "publish a release": ["client/src/publish.ts", "service/api/publish.go", "service/db/releases.sql"]
  },
  "experiments": [{
    "name": "release list at 100k rows",
    "protocol": "Same host and snapshot. Five warm-cache runs per revision, 20 readers.",
    "metric": "p95 ms",
    "max": 120,
    "baseline": [95, 98, 92, 91, 96],
    "candidate": [150, 162, 158, 141, 155]
  }]
}
```

Each journey needs two distinct files. Use paths shown by the plan and Go `path.Match` patterns. A star does not cross a slash. Experiments accept at least three nonnegative values per series. The engine compares medians against an upper bound and sends the protocol and values for critique. It never launches workloads. Supply only shareable measurements. Reports contain summaries and may quote supplied data.

### Open a saved report

Open [viewer.html](viewer.html) from the checkout in a browser (on macOS, `open viewer.html`). Choose or drop the JSON file. The viewer works offline without installation or a server. It has no network requests, analytics or persistent browser storage. It treats report content as text. On GitHub, download the HTML first.

Each completed or partial evaluation prints its JSON path on stderr. By default it writes a new timestamped file under the OS user configuration directory in `team-loco/evals/reports`. Use `-out path.json` for a specific new file. Existing files are never overwritten. Plans, research prefetches and invalid invocations do not produce evaluation reports. Markdown stays on stdout.

The v1 JSON contains snapshots, groups, exclusions, assignment coverage, gaps, research links, topology, experiment summaries, observations with citations, challenges, comparison data, attempts and totals. Keep reports private. Quotes, issue text, paths and error details may expose internal information. No complete source archive, raw agent stream or prompts are attached.

`-baseline` compares observations by path, trimmed quote and reviewer, regardless of line number or cache reuse. Repeated anchors are counted separately. A move, rewritten quote or new reviewer can look new. A missing observation can indicate a partial run or disagreement. History never infers that an issue was fixed.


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

Use `-topic mutation-testing` for automatic candidate discovery. This sends only the explicit public topic to GitHub search and takes up to three non-archived public results. Prefetch with `-fetch-research -topic mutation-testing` before offline planning. Search ranking does not establish adoption. You can also select **public** GitHub projects yourself. The combined limit is six. The engine retrieves repository metadata and the latest published release with up to 3,000 characters of notes via unauthenticated HTTPS. Project requests contain public names, never source text. A missing release is allowed. Other retrieval failures stop the run. The offline plan requires already cached references.

Evidence expires after seven days by default. Adjust `-research-ttl` or refresh with `-fetch-research`. A normal review fetches missing or expired references. Identical refreshed evidence preserves review hits. A change in the supplied metadata or release notes invalidates all prompts using it. Reviewers consider relevance and migration costs across roles. A GitHub release does not establish market adoption or industry consensus. There is no autonomous web search or independent validation of research claims.

## Evaluate evals

```sh
go vet ./...
go test -race ./...
mkdir -p reports
go build .
node viewer.test.mjs
./evals -system -profile self.md *.go viewer.html > reports/self.md
```

The CI workflow runs the regression suite, plans its own system review and opens a synthetic CLI report in Chrome on pull requests and main. Live self-review is explicit so an incoming pull request cannot trigger paid reviews or inherit provider credentials. Repeat it on trusted revisions. Preserve known failures as behavioral tests, including cases where a bad reviewer response would hide an issue. A citation establishes that source text exists. A person or independent experiment still has to verify the claim.

## Read the report

An exit status of zero means all scheduled submissions passed source validation and no required work was left incomplete, even if the report lists issues. A failed provider, malformed response or unsupported citation makes the run partial and returns nonzero. Use `-retry` to opt into one additional attempt per failed reviewer. A failed attempt remains in the usage table. Providers can independently report the same defect.

The footer separates fresh input, cached reads, cache writes and output per model, reviewer and attempt. It uses terminal ACP counters, including auxiliary models when reported. Reasoning is part of output. An incomplete model breakdown falls back to the aggregate if available. Missing counters or costs remain unknown.

Use `-rates private-rates.json` to supply your own prices in USD per million tokens. Keys must match reported model IDs. Example with **fictional** prices:

```json
{"example-model":{"input":2,"read":0.2,"write":2.5,"output":10}}
```

Provider cost and rate-card estimates describe overlapping usage. Neither is proof of a subscription charge. A subtotal shows how many attempts or model rows supplied the necessary data. Amounts do not include infrastructure or work outside this run.

## Limits

Graphs are static and partial. The evaluator does not infer all indirect dependencies, establish market consensus, run experiments, confirm fixes or prove that all defects were found. Live self-review requires trusted local provider configuration.

MIT licensed.
