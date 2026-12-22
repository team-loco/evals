# evals

A report-only CLI for evaluating software design and testing strategy. It reads selected files or committed Git trees and sends bounded groups to Codex and Claude Code through [acpx](https://github.com/openclaw/acpx). It checks citations, reports issues and counts provider usage. It does not run the target’s tests, build or linters, apply fixes or create tickets.

## Development and test checkouts

For a plan or Go tests, skip npm entirely. For browser checks use `npm ci --ignore-scripts`. The project .npmrc omits optional dependencies by default. That leaves the large platform-specific Claude and Codex executables out of each temporary checkout. Remove the generated node_modules directory in your own disposable checkout after verification.

Use one trusted live installation with the matching lockfile. On a Mac with the scheduled worker installed, pass `-acpx "$HOME/Library/Application Support/team-loco/evals/worker/current/node_modules/.bin/acpx"` to the CLI from a separate checkout. The scheduled installation includes its own dependencies. Installing it requires no npm install in the checkout.

## Run locally

Use Go 1.27+, Node 22.13+ and credentials already configured for the [Codex](https://github.com/openclaw/acpx/blob/main/agents/Codex.md) and [Claude](https://github.com/openclaw/acpx/blob/main/agents/Claude.md) ACP adapters. Run from the project root.

```sh
npm ci --ignore-scripts --include=optional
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
  F[Declared journeys, trace aggregates and simulations] --> G[Journey and experiment reviews]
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

### Compare observed calls with modeled failures

```sh
./evals -traces private/spans.json -config private/system.json -plan ../service ../client
./evals -traces private/spans.json -config private/system.json -batch ../service ../client
```

Use one local [OTLP JSON traces export](https://opentelemetry.io/docs/specs/otel/trace/data-model/) up to 32 MiB. Keep it outside the reviewed tree. Pass it only via `-traces`. Any explicit source input is shared as source. Service names must be safe to send to the selected providers.

The reader joins parent and child within the same trace even if the child appears first. It aggregates cross-service span pairs, child spans with error status and nearest-rank p95 duration among timed child spans. The reviewers get service names and aggregates. Trace IDs, span names, arbitrary attributes and payloads stay out of the aggregates. Missing parents appear as gaps. Counts describe sampled spans and may differ from actual request volume. A sampled call doesn't establish a required dependency.

Add any of these fields to the same system configuration as journeys and measured experiments.

```json
{
  "requires": {
    "checkout": [["api"]],
    "api": [["db1", "db2"], ["identity"]],
    "identity": [],
    "db1": [],
    "db2": []
  },
  "outages": {"shared-zone": ["db1", "db2"]},
  "loads": [{"metric": "bytes", "fixed": 5, "perEntity": 2, "budget": 200005}]
}
```

Every inner group needs one surviving member. Declare all components, including leaves. The simulator removes each component individually, then each named outage independently. It propagates losses until no more components fail. In this example checkout survives loss of one database. Losing both databases or identity disables the API, then checkout. This model assumes immediate failover within a group and a functioning initial system. It cannot predict startup ordering, degraded performance, quorum protocols or recovery time.

The synthetic load example calculates fixed cost plus entity count times marginal cost at 10,000, 100,000, 1 million and 10 million entities. At 100,000 the estimate equals the budget. At 1 million it exceeds the budget. The evaluator never infers a real marginal cost from static code. Reviewers challenge the assumptions and compare available samples. Open **Coverage** in the viewer to see the system map and experiment results.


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

The engine groups tracked sources under their nearest recognized manifest, including hidden and nested modules. Groups above 128 KiB split into separate prompts with a cross-group coverage warning. Git text files up to 2 MiB are eligible. The engine keeps the complete source for policy and dependency checks and splits large files into excerpts for local and boundary reviews. Long lines split at UTF-8 boundaries. Citations retain the original path and line. A split leaves an explicit gap for interactions across excerpts. Files over 2 MiB, binary content masquerading as text and separate Git submodules remain gaps. Symlinks and unsupported file types are excluded and listed. Supply submodule roots separately. Results describe only the analyzed portion of the software.

### Review assignments

- Codex and Claude examine architecture and reliability independently.
- Groups with test, mock or CI candidates also get a test fidelity review and a testing strategy review. Reviewers look for regressions that could survive green CI, weak assertions, fake-only tests, redundant checks, flakiness and misplaced testing costs.
- Each repository gets a separate CI scope review comparing workflow contents with the module inventory, including groups with no apparent tests. The generated `@inventory/` source uses filename heuristics. It cannot prove that an indirectly selected job ran.

### Incremental runs

The default limit is 12 reviewer calls with at most four in flight. The engine refuses a larger plan before dispatch. With `-batch` it instead processes what fits and marks unfinished work partial. Repeat the same invocation to advance. With `-retry` reserve two calls per uncached task. Repeated failures can require intervention before later tasks run. This is a call cap, not a token or currency cap.

Successful submissions are stored separately under the user cache directory in `team-loco/evals`. Choose a trusted private directory with `-cache`. Reports and evidence may contain private code excerpts. The engine rebuilds the deterministic inventory locally, hashes numbered content and review instructions, and revalidates cached citations. On a warm run, only changed or expired assignments consume provider calls. Failed submissions are never written. A reverted input can reuse its earlier valid result.

The review lifetime defaults to 30 days. Use `-ttl 24h` to shorten it, `-refresh` to replace results on success or `-epoch name` to distinguish model versions, deployment assumptions or a new review policy. Changes to an adapter in place or a provider’s default model are not discovered automatically. Cache matches describe the supplied context only. Cross-module invalidation follows known dependency edges. It does not infer semantic equivalence.

### Public framework evidence

```sh
./evals -fetch-research -research microsoft/playwright,testcontainers/testcontainers-go
./evals -research microsoft/playwright,testcontainers/testcontainers-go -plan .
./evals -research microsoft/playwright,testcontainers/testcontainers-go -batch .
```

Use `-topic mutation-testing` for automatic candidate discovery. This sends only the explicit public topic to GitHub search and takes up to three non-archived public results. Prefetch with `-fetch-research -topic mutation-testing` before offline planning. Search ranking does not establish adoption. You can also select **public** GitHub projects yourself. The combined limit is six. The engine retrieves repository metadata and the latest published release with up to 3,000 characters of notes via unauthenticated HTTPS. Project requests contain public names, never source text. A missing release is allowed. Other retrieval failures stop the run. The offline plan requires already cached references.

Evidence expires after seven days by default. Adjust `-research-ttl` or refresh with `-fetch-research`. A normal review fetches missing or expired references. Identical refreshed evidence preserves review hits. A change in the supplied metadata or release notes invalidates all prompts using it. Reviewers consider relevance and migration costs across roles. A GitHub release does not establish market adoption or industry consensus. There is no autonomous web search or independent validation of research claims.

### Research outside GitHub

```sh
./evals -fetch-research -papers "mutation testing"
./evals -papers "mutation testing" -plan ../service
./evals -papers "mutation testing" -batch ../service
```

Use a public phrase only. The engine sends this phrase to [Crossref](https://www.crossref.org/documentation/retrieve-metadata/rest-api/rest-api-filters/), without repository contents or identifiers. It considers up to twelve results published since the start of the month five years ago, keeps up to three titles containing the phrase, and supplies up to 2,000 characters of each abstract. DOI links appear in the report. An empty result stops the run. The search follows the research TTL and refreshes at the change of month. Combine it with explicit projects or a public topic. A title match can still be irrelevant. Reviewers should consider methodology, recency and contrary evidence before applying any result.

## Evaluate evals

```sh
go vet ./...
go test -race ./...
mkdir -p reports
go build .
node viewer.test.mjs
./evals -self -plan
./evals -self -retry -max-calls 24 > reports/self.md
```

Rebuild the binary before evaluating edits. The self-review uses embedded Go sources including tests, the viewer and its browser test, the self-check workflow, dependency manifests and review objectives. The plan lists exact inputs and a fingerprint. Review the build tree for private files before building a distributable binary. Four assignments examine evidence, accounting, testing and the viewer. The Go test reviewer receives the tests and production code together. Evidence and budget reviewers skip test fixtures. The viewer reviewer gets the browser code, browser tests and report path. Each assignment hashes its own inputs. Each provider also receives two isolated release gates. Each provider must cite the flawed conditional, demonstrate a failing pair of inputs with the observed and required publish decisions, and receive support from the other provider. Both inputs and outcomes are checked against the truth table. The valid gate must remain unflagged. A missed control, unexpected citation, failed review or pending challenge makes the run partial. The synthetic control findings are labeled separately from the evaluator source.

GitHub Actions runs deterministic checks for PRs, main pushes and manual dispatch. Its self-review command plans only. The worker regression uses local stub adapters. No hosted step needs a provider secret.

### Automatic review feedback

Before planning, evals reads the last 24 saved reports, the latest self-check from the same private cache and an optional explicit baseline. Use a separate cache per trust boundary. A baseline can seed a new cache. Failed JSON selects formatting instructions for that provider and role. Disagreement or missing support adds a caller and counterexample check. Overlapping citations prompt consolidation. A missed release control prompts an exhaustive check. The worker bypasses cached answers for that failed control and its challenge until it passes. The next self-check retains its control strategy after the original miss leaves the recent history. Only fixed instructions enter the prompt. No historical source, reviewer prose or generated code is executed or sent back. Changed instructions change the cache key for the affected assignments. An explicit retry after malformed JSON also asks for corrected formatting. A single JSON Markdown fence is accepted only around an otherwise valid document.

Inspect Coverage for the applied signals, known tokens lost to failed attempts, related citations and severity reductions. Challenges run without the author's priority. A material claim supported at its own source line or a neighbouring line stays uncertain without a second location, except for the single-line release controls. A different citation alone cannot establish truth. When supported at a lower priority, the report keeps the initial rating in `originalSeverity`. The `evidenceGroup` field links reviewed claims on the same or adjacent line, including disagreements. Related observations remain individually searchable. Proximity does not establish a shared cause.

The scheduler uses its own self-review cache. Product runs learn from their own cache when next invoked. The worker never modifies source or installs generated instructions. A changed prompt is a trial, not proof of improvement. Compare like-for-like inputs and check the seeded controls, unresolved impacts and failed tokens before trusting a result.

### Use two Codex models locally

The default pairs Codex with Claude. To keep the same assignments and use only Codex on one machine, create `$HOME/.config/team-loco/evals/codex.json` with two distinct model IDs available to your subscription. Replace the example values with the exact IDs reported by the adapter.

```json
{"primary":"your-primary-model","secondary":"your-secondary-model"}
```

Both the CLI and scheduled worker read the file on every new run. The primary model takes the usual Codex assignments and the secondary takes the usual Claude assignments. Each challenges the other in a fresh session. This separates models within one provider. It does not offer cross-provider independence. The worker skips Claude login checks in this mode. The adapter packages stay installed so removing the file restores the original setup on the next run.

Check the identities with `evals -self -plan`. Use `-require-codex` to fail if the policy is missing. The worker enforces this whenever it skips the Claude preflight. The reviewer label and cache key include the model. A malformed configuration stops the run. Missing or mismatched model accounting rejects the answer while retaining the attempt cost. Existing reports keep their original provider identities.

### Local subscription worker

Use the same signed-in account for the worker and the CLI logins. The foreground worker requires Bash, jq, Node on PATH, the locked npm dependencies and a built evaluator. It checks the pinned adapters’ bundled executables for a ChatGPT login and a first-party Claude Pro or Max session. The worker strips inherited API keys and cloud configuration, checks the acpx configuration for overrides and stops before review if those checks fail. Keep the account's provider configuration trusted. Login checks cannot determine subscription balances or guarantee how providers bill overages.

```sh
npm ci --ignore-scripts --include=optional
go build .
bash worker/run.sh "$HOME/.local/state/evals" check
bash worker/run.sh "$HOME/.local/state/evals"
```

The first invocation checks both logins and plans without dispatching. The second spends subscription usage on the embedded evaluator only. It has a 24-call cap including retries and challenges. This is not a token cap. Successful assignments can be reused for 30 days. Reinstalling at the same logical path preserves reuse. Changing the npm lockfile invalidates cached worker reviews. Each run gets a private directory with a worker log and exit code. Runs reaching export include Markdown and JSON. The latest JSON becomes the next baseline, even if partial. A preflight failure leaves the previous report in place. A partial review or evaluator P0/P1 exits nonzero, including disputed claims. Read the challenge before acting. Keep the ledger and reports private. They persist until removed.

### Schedule on macOS

From a reviewed checkout, run `bash worker/install-macos.sh`. This installs a copy of the current build, its pinned adapters and the viewer. A per-user LaunchAgent runs Mondays at 05:17 machine time while logged in. Installing performs a preflight only. Reinstall after approving an updated build. Keep files and reports outside the generated build directory. A successful upgrade removes the previous build. A failed preflight discards the staged copy. If launchd rejects the replacement, the installer restores the previous build and registration. The job never fetches or runs new revisions by itself.

```sh
root="$HOME/Library/Application Support/team-loco/evals/worker"
launchctl print "gui/$(id -u)/build.loco.evals.self"
# Start a real run now, outside the normal schedule
launchctl kickstart "gui/$(id -u)/build.loco.evals.self"
# The launcher logs the directory of each invocation
tail -1 "$root/launch.log"
# Load "$root/runs/latest.json" in viewer.html
```

To disable it, run `launchctl bootout "gui/$(id -u)/build.loco.evals.self"` and remove `~/Library/LaunchAgents/build.loco.evals.self.plist`. This leaves private reports intact.

### Move to a home lab

Disable the Mac job first. Install a reviewed checkout on the new host, build for that machine, install the locked npm dependencies with `npm ci --ignore-scripts --include=optional`, and sign in there using both CLIs. Avoid copying authentication files. Test the foreground command in check mode under the service account. Schedule the same foreground command without the word `check` using one cron job or systemd timer. Use a private absolute state path, a PATH with the required tools and a single active run per state directory. For example, with the checkout under `/srv/evals` and a user crontab on Linux:

```cron
17 5 * * 1 /usr/bin/flock -n /srv/evals-state/worker.lock /bin/bash /srv/evals/worker/run.sh /srv/evals-state
```

Create the private state directory before installing the cron entry. Transfer a closed ledger and report directories only if history is needed. Recreate the absolute latest report link for the destination path.


## Read the report

An exit status of zero means all scheduled submissions passed source validation and no required work was left incomplete, even if the report lists issues. A failed provider, malformed response or unsupported citation makes the run partial and returns nonzero. Use `-retry` to opt into one additional attempt per failed reviewer. A failed attempt remains in the usage table. Providers can independently report the same defect.

The footer separates fresh input, cached reads, cache writes and output per model, reviewer and attempt. It uses terminal ACP counters, including auxiliary models when reported. Reasoning is part of output. An incomplete breakdown or conflicting output count falls back to the terminal aggregate when available. Model rows can split undifferentiated input into fresh and cached tokens. Missing counters or costs remain unknown.

Use `-rates private-rates.json` to supply your own prices in USD per million tokens. Keys must match reported model IDs. Example with **fictional** prices:

```json
{"example-model":{"input":2,"read":0.2,"write":2.5,"output":10}}
```

Provider cost and rate-card estimates describe overlapping usage. Neither is proof of a subscription charge. A subtotal shows how many attempts or model rows supplied the necessary data. Amounts do not include infrastructure or work outside this run.

## Private ledger and recovery

The build requires CGO and a C compiler for SQLite. Keep `-cache` on a trusted local filesystem. Evaluation runs create a private `reviews.sqlite` there. This database now owns cached review results. Old loose JSON review entries are not imported. Research responses are cached separately. Use a persistent private directory instead of an evictable system cache for durable history. Keep reports, cache directories and private configuration outside source inputs.

```sh
./evals -cache "$HOME/.evals" -out reports/first.json testdata/broken.txt
./evals -cache "$HOME/.evals" -recover "$(jq -r .runId reports/first.json)" -out reports/restored.json
```

Run IDs also appear on stderr. Every attempt reserves one call before dispatch. A six-minute lease outlasts the five-minute worker deadline. A second coordinator cannot claim a live lease or accept a superseded response. Commit usage and validated evidence together. A failed or interrupted attempt never replaces the last good result. Rerun the same inputs to reuse finished assignments and issue a new run ID and budget. A crash after provider dispatch can still incur a charge even if the client never receives usage. One host and one local database are the coordination boundary. Avoid simultaneous writers to separate restored copies.

The engine saves the final JSON and checksum before exporting. Recover complete or partial reports without source files or providers. A recovery requires a new path. Hash checks detect accidental corruption, not a malicious database owner. Stop workers before copying a database. Back up and restore only within a private, owner-controlled location. Database snapshots include sensitive findings, citations and usage. Retain or delete them according to your local policy.

## Policy and independent assessment evidence

```sh
./evals -policy private/policy.json -plan ../service
./evals -policy private/policy.json -assessments private/records.json -batch ../service
```

A policy enables system review. An example policy follows. Replace the key placeholder with the base64-encoded 32-byte Ed25519 public key of the independent authority. Keep the signing key outside the evaluator.

```json
{
  "maxCalls": 8,
  "allowResearch": false,
  "deny": ["service/private"],
  "controls": {
    "approval": {
      "files": ["service/api/approve.go", "service/api/roles.go"],
      "requirement": "Only owners may approve a release.",
      "authority": "<public key>"
    }
  }
}
```

Explicit file inputs use cleaned relative paths and may not traverse symlinks. A deny pattern matches a path using Go path.Match, or a literal directory prefix. A match aborts dispatch. The cap can only lower the CLI budget. Outbound public research requires explicit permission under a policy. Optional `pins` maps every repository label to its expected full commit hash. A pinned run rejects additional roots or loose inputs. Use the plan to verify the source list. Protect the policy and assessment files themselves, as well as all profiles, experiment inputs and private data.

The control scope printed by the plan covers the identifier, approved authority, requirement, selectors, matching paths and content. Two defensive reviewers examine the requirement. Models cannot issue approvals. Import a JSON array of records with `control`, `scope`, `reference`, `verdict` (pass or fail), `expires` (Unix seconds) and `signature` (base64). Sign the exact UTF-8 fields in this order, separated and terminated by LF.

```text
evals-assessment-v1
<control>
<scope>
<opaque reference>
<verdict>
<expires>
```

Store only an opaque ID in the reference. Never supply raw assessment notes. The evaluator checks signatures and marks missing, expired, failed or superseded evidence as a coverage gap. A changed scope requires a new assessment. A valid attestation confirms what the authority signed. The evaluator does not perform penetration tests.

## Database locks

System reviews inventory explicit row, table and advisory lock candidates in SQL. These are line-based heuristics. Implicit locks, dynamic SQL and multiline clauses can escape discovery. Named query calls in Go are associated by method name. Check for unrelated methods with the same name. Every packet keeps the SQL and as many callers as fit. Two specialists examine the invariant and availability independently. Each unmeasured candidate is a gap.

For each lock, document its owner, transaction boundary, acquisition order, protected invariant and cancellation behavior. Use a disposable database with the actual migration and caller. Compare the same bounded transaction sequence with and without the lock only in the fixture. Check lost updates, duplicate work, ordering violations and recovery after cancellation. Separately measure unrelated users' progress, acquisition delay, blocking time, active and queued connections, timeout count and post-release recovery. Compare direct connections with the deployed pooler before making production claims. Stop when the approved time or resource envelope is reached.

The following synthetic example is a schema illustration. Put the `lockTrials` array in the system configuration. Copy the path, line and digest from the plan. The digest covers the SQL file and matched callers. Recheck environmental assumptions separately whenever the schema, workload or pool settings change.

```json
{
  "lockTrials": [{
    "source": "service/db/jobs.sql:2", "digest": "<digest>",
    "invariant": "Only one worker can claim the job",
    "protocol": "Two fixture workers, isolated database, direct pool",
    "withViolations": 0, "withoutViolations": 1,
    "pool": 4, "waiters": 1, "timeouts": 0, "limitMS": 40,
    "lockWaitMS": [50], "acquireMS": [3], "baselineMS": [2],
    "unrelatedMS": [75], "recoveredMS": [1]
  }]
}
```

The viewer's Coverage tab lists the measured p95s, sample sizes and unrelated latency budget. Supplied data is not independent proof. A small sample or zero violations cannot establish redundancy or safe capacity. Capture at least 1,000 observations for warm tail comparisons, independent repetitions, a separate idle baseline, busy and quiet tenants, and bounded contention around the actual connection limit.

## Compare an architecture decision

Tie a decision to a named flow. Both reviewers see the same endpoints, requirement and named trials. One checks what the current design protects. The other checks the alternative and what removing the dependency would cost. Each reported issue still goes to the other provider for challenge.

This synthetic example measures speed. Those timings alone cannot establish durability.

```json
{
  "flows": {"publish": ["reports/api.txt", "reports/worker.txt"]},
  "decisions": {
    "publish": {
      "incumbent": "managed queue",
      "alternative": "direct dispatch",
      "requirement": "Accepted work survives a worker restart",
      "experiments": ["receipt"]
    }
  },
  "experiments": [{
    "name": "receipt", "metric": "receipt latency in ms", "max": 5,
    "protocol": "Synthetic samples for the same payload on one host",
    "baseline": [10, 11, 12], "candidate": [1, 2, 3]
  }]
}
```

```sh
mkdir -p reports
echo 'enqueue()' >reports/api.txt
echo 'ack()' >reports/worker.txt
# Save the example above as reports/decision.json
./evals -config reports/decision.json -plan reports/api.txt reports/worker.txt
```

Use the incumbent as the baseline. The maximum applies to the candidate median. Omit the experiment list for a static comparison with an explicit evidence gap. Ambiguous or missing trial names stop planning. The system configuration accepts up to 8 MiB for raw measurements. Each joint review still has a 128 KiB source budget. Keep sensitive samples private. Decision trials go to both providers.

## Change impact

System runs key consumer reviews on reachable producer modules for resolved Go imports and npm declarations. For indirectly connected checkouts, add `"dependsOn": {"client": ["service/api"]}` to system configuration using the module labels from the plan. The left side consumes the right side. Cycles terminate. A producer change invalidates downstream consumers and journeys touching them, while disconnected modules retain their results. Include a journey with the specific files to let reviewers see both implementations. The dependency graph is conservative and cannot infer every external connection.

## Limits

Graphs combine partial source analysis with optional sampled traces and operator declarations. The evaluator does not infer all indirect dependencies, establish market consensus, run target workloads, confirm fixes or prove that all defects were found. Live self-review requires trusted local provider configuration.

MIT licensed.

## Reproduce a Loco evaluation

Keep trusted Git checkouts named `core` and `fleet` beside this clone. The public profile supplies eleven journeys and two architecture comparisons. Keep credentials, policy, traces, actual measurements and reports local.

```sh
go build .
./evals -profile profiles/loco/review.md -config profiles/loco/system.json -plan ../core ../fleet
bash profiles/loco/measure.sh
```

The optional script requires Bash, jq, Docker with the exact PostgreSQL image from the Core control plane chart already cached, and the Go dependencies for Core. It builds a separate probe against a temporary clone. Three network-disabled databases apply Core migrations and use only synthetic records. The evaluator itself runs with a zero call budget. The script prints the private run directory. Open its partial `report.json` in the viewer and inspect Coverage.

The comparison changes the first transaction's counter read. A second publisher uses the normal application path in both runs. The probe checks for rejected duplicate positions and missing stream entries. A separate experiment measures 1,000 reads before, during and after one publisher waits, per database. The block is confirmed in PostgreSQL. The wait sample is a lower bound taken before release. A failed probe aborts the run. The 1 ms budget is illustrative. Empty table reads do not establish API latency, pool saturation or availability under sustained load.

The generated `config.json` binds trials to a Core revision in addition to the SQL and caller digest. A mismatched revision marks the evidence stale. Rerun after database or environment changes. For a bounded provider review, replace RUN below with the printed directory and supply a private policy and rates. Repeat with the same inputs to continue.

```sh
./evals -profile profiles/loco/review.md -config "$RUN/config.json" -policy "$POLICY" -rates "$RATES" -batch -max-calls 12 ../core ../fleet
```

## Review one journey first

Use the optional `reviewFlow` field to spend a small budget on a single named flow and its architecture comparison. For example, review worker delivery across Core and Fleet before dispatching module reviews.

```sh
mkdir -p reports
jq '.reviewFlow = "worker delivery"' profiles/loco/system.json >reports/worker.json
./evals -config reports/worker.json -profile profiles/loco/review.md -plan ../core ../fleet
```

Inspect the plan before removing `-plan`. The selector must name a configured flow. Blank, null and unknown names fail. Full discovery and policy checks still apply. Only that journey, its optional decision and their challenges go to providers. An intentionally scoped report stays partial and identifies how many groups are outside scope. Local experiment summaries can include results for other groups. The research inputs and profile still apply to every dispatched prompt.

Omit the field to run the full system with the same profile, evidence and cache. The full run can reuse identical reviews. Changes to upstream dependencies still invalidate affected reviews. Selection limits dispatch, not authorization. Use a trusted policy to restrict inputs.

## Product behavior

A shortcut can make a workflow easier while changing what a user actually gets. Add a question under `productQuestions` for any declared journey that needs this review.

```json
{
  "flows": {"copy": ["guide.txt", "lookup.txt"]},
  "productQuestions": {"copy": "Should a copied setting require a successful rollout? What happens if the newest edit was canceled?"}
}
```

Each configured journey adds one Codex review to the ordinary plan. Claude challenges each distinct finding within the remaining budget. As with other scoped reviews, a selected experimental run replaces ordinary dispatch. A question must match a declared flow. Keep it under 1,500 bytes and treat it as a hypothesis. Include both the documented promise and its implementation in the selected files.

The reviewer can conclude that the shortcut is justified and return no issues. For conflicts the report records the user expectation, a specific counterexample, the cost of the tempting alternative and a decision with an acceptance check. The JSON stores those fields in `findings[].behavior`. The viewer offers a **Product behavior** tab when these findings exist. A supported observation still needs product judgment.

To inspect the variable reference journey in the Loco profile without sending any code to providers, run

```sh
mkdir -p reports
jq '.reviewFlow="variable references"' profiles/loco/system.json >reports/variables.json
./evals -plan -config reports/variables.json -profile profiles/loco/review.md ../core ../fleet
```

## Experimental reviews with stretch goals

Does asking for a radical improvement uncover a real problem the ordinary question missed? Pick one named journey. The experiment replaces ordinary dispatch for that run. It uses the same source and provider within each pair and changes only the ambition of the question.

| Provider | Control | Stretch |
|---|---|---|
| Codex | Identify avoidable code and displaced responsibilities | Remove 50% of production lines while preserving every feature |
| Claude | Identify avoidable work on the critical path | Make end-to-end p95 latency 100× faster at the same workload |

Both arms must preserve behavior and safety guarantees, account for tradeoffs and describe a test that could disprove the idea. The evaluator makes no edits or benchmark claims. Empty answers are valid. Each claim goes to the other provider without the arm label for independent review. Identical challenges share evidence.

From a checkout with local providers configured, substitute your own configuration and journey if needed.

```sh
mkdir -p reports
jq '.reviewFlow="dashboard startup" | .stretchGoals=true' profiles/loco/system.json >reports/stretch.json
./evals -plan -config reports/stretch.json -profile profiles/loco/review.md ../core ../fleet
# Live dispatch sends the selected source and profile to the providers.
./evals -config reports/stretch.json -profile profiles/loco/review.md -max-calls 12 \
  -out reports/experimental.json ../core ../fleet >reports/experimental.md
```

Open the separate JSON in the viewer. The Experimental group identifies the journey. Compare control-size with stretch-size and control-latency with stretch-latency. Four initial calls leave room for eight challenges under this cap without retries. As with any focused review the report stays partial and the command exits nonzero. Check gaps and coverage for pending or failed reviews before comparing. Reuse the same inputs to finish pending challenges. For a fresh repeat use a new epoch for both arms.

Group claims by underlying cause. Which independently supported issues appeared only under pressure? Count disputed claims, unknowns, token cost and duplicate observations as well. A supported observation establishes neither feasibility nor the size of the gain. Verify behavior parity and collect paired workload measurements separately before attributing a speedup. One pair cannot establish that a prompting strategy works generally.

### Pick a predefined question or invent one

The [Loco question library](profiles/loco/questions.json) includes one experiment per journey. For example, could unrelated tenants keep their p99 latency under a 100× traffic imbalance? Could a deployment provider be replaced without editing clients? Targets are deliberately demanding. A constraint that makes one impossible can itself be useful evidence.

```sh
mkdir -p reports
jq --arg flow 'event publication' --slurpfile library profiles/loco/questions.json \
  '.reviewFlow=$flow | .stretchQuestion=$library[0][$flow]' profiles/loco/system.json >reports/trial.json
./evals -plan -config reports/trial.json -profile profiles/loco/review.md ../core ../fleet
```

For a custom question set `stretchQuestion` to an object with a lowercase topic slug, a neutral `question` and an ambitious `target`. Each provider gets both arms. Keep the target out of the neutral question. Use only one of stretchQuestion, brainstorm and stretchGoals per run.

### Ask agents for new questions

```sh
mkdir -p reports
jq '.reviewFlow="event publication" | .brainstorm=true' profiles/loco/system.json >reports/ideas.json
./evals -plan -config reports/ideas.json -profile profiles/loco/review.md ../core ../fleet
# Live review sends selected sources and the profile to providers.
./evals -config reports/ideas.json -profile profiles/loco/review.md -max-calls 8 \
  -out reports/proposals.json ../core ../fleet >reports/proposals.md
```

The scoped run exits nonzero. Inspect gaps and review each proposal as untrusted input. Codex and Claude each propose up to three new questions grounded in cited constraints. The independent verdict addresses the observed problem. It cannot validate an imagined improvement. No proposed trial starts automatically.

```sh
jq '.findings | to_entries[] | {index:.key, proposal:.value.proposal}' reports/proposals.json
# Replace 0 with a reviewed selection. The plan shows scope before any live dispatch.
jq --argjson i 0 --slurpfile r reports/proposals.json \
  'del(.brainstorm) | .stretchQuestion=($r[0].findings[$i].proposal // error("missing proposal"))' \
  reports/ideas.json >reports/trial.json
./evals -plan -config reports/trial.json -profile profiles/loco/review.md ../core ../fleet
```

To run the selected question replace `-plan` with `-max-calls 12 -out reports/results.json`. Check that the same journey is selected. As above, grouping and challenger verdicts help compare observations. They cannot establish performance gains.

## Measure startup from two trusted static builds

Use a local installation of Chrome and two dedicated, self-contained build directories. Choose a selector that becomes visible when the same user action is possible in both builds. Use synthetic data. Neither directory should contain private files. This optional runner executes JavaScript in Chrome. Request interception is not an OS sandbox. Only run trusted builds.

```sh
mkdir -p reports
node browser.mjs ../before/dist ../after/dist 'main[data-ready]' 200000 1200 >reports/browser.json
./evals -config reports/browser.json -plan ../web
```

The last arguments set the maximum median external script body bytes and time to readiness in milliseconds. The runner opens index.html in a new browser context for each sample. Three pairs alternate which build goes first. The output includes the selector and SHA-256 fingerprints of the loaded assets for each sample. Use a selector without credentials or private identifiers. The clock starts at navigation and stops when the selector is observed. Count script requests through 500 ms after that observation. An asset served twice counts twice. Inline JavaScript, compressed transfer size, authenticated routes, real network latency and long-term memory usage are outside this experiment. External requests, missing assets, page errors, unexpected popups or an absent ready selector invalidate the run.

To supply the results to both reviewers of the Loco dashboard, combine them with the profile. The comparison is valid only if the two builds actually implement the two strategies under evaluation.

```sh
jq --slurpfile sample reports/browser.json '
  .experiments = $sample[0].experiments |
  .decisions["dashboard startup"].experiments = [.experiments[].name] |
  .reviewFlow = "dashboard startup"
' profiles/loco/system.json >reports/startup.json
./evals -config reports/startup.json -profile profiles/loco/review.md -plan ../core ../fleet
```
