# repo-context

repo-context generates a local repository guide for engineers and AI coding agents and serves it over MCP.

## Motivation

Agents and new engineers guess how a repository works. The root test command may miss the package they changed, and ownership rules can override each other deep in a monorepo.

## Example

Generate a checked context file and query the same scanner through an MCP server. Try this from the project root with the binary built below.

```sh
./repo-context scan --repo testdata/mixed
```

The JSON begins with this excerpt from the [mixed fixture](testdata/mixed.golden.json).

```text
{
  "languages": {
    "Go": 2,
    "SQL": 1,
    "TypeScript": 3
  },
  "frameworks": [
    "testing",
    "vitest"
  ],
```

## Installation and quick start

Use Go 1.26.12 or a newer patched release and Git. The Go build needs the modules in go.sum available locally or through your usual Go proxy. The built program works offline.

```sh
git clone https://github.com/ohanyere/repo-context.git
cd repo-context
make build
./repo-context scan --md CONTEXT.md
./repo-context check
./repo-context serve
```

The last command waits for MCP messages on stdin. Close stdin to exit. For JSON on stdout, use `scan` alone. Use `scan --repo . --json context.json --md CONTEXT.md` for paired files. Choose dedicated output names inside the selected repository. Outputs replace regular files, and parent directories must already exist. Relative paths start at the repository root.

## Usage

1. Run the trusted binary from your checkout. Review the report, especially warnings and guessed commands. Track CONTEXT.md. If you generate paired reports, keep both available for check.
2. Run `repo-context check` in CI with the same Git history depth. Regenerate when source contents, paths, conventions or the sampled commit style change.
3. Configure a stdio MCP client with the installed binary on PATH. Set its working directory to the checkout or set `REPO_CONTEXT_REPO`. Restart the server to refresh its snapshot.

```json
{"mcpServers":{"repo-context":{"command":"repo-context","args":["serve"]}}}
```

### Agent session

Run `make e2e` to reproduce the [wire transcript](docs/evidence/tests.txt). The example agent investigates a change to the catalog API in testdata/mixed.

| Tool and arguments | What the agent learns |
| --- | --- |
| get_repo_overview() | Go and TypeScript share the repository. Start with README.md. |
| list_services() | api contains a Go main package and web contains package.json. |
| get_commands({"path":"api/main.go"}) | In api, review go build ./..., go test -race ./..., go vet ./... and the single-test template. |
| get_owners({"path":"api/main.go"}) | Ask @backend for review. |
| find_related_tests({"file":"api/main.go"}) | Inspect api/main_test.go. |
| get_danger_zones() | Check api/migrations and avoid vendor, web/src/generated.ts and .env.example. |

The [official Go SDK](https://github.com/modelcontextprotocol/go-sdk/tree/v1.7.0) handles stdio, schema validation and negotiation. The integration suite covers [current version discovery](https://modelcontextprotocol.io/specification/2026-07-28/basic/versioning), [tool discovery and calls](https://modelcontextprotocol.io/specification/2026-07-28/server/tools) and [initialize for older clients](https://modelcontextprotocol.io/specification/2025-11-25/basic/lifecycle).

## How it behaves when things fail

Try changing a source comment after generation, then run `./repo-context check`. A missing or stale report returns a nonzero exit code. Errors go to stderr. Unreadable and malformed inputs produce warnings where detected. Missing CODEOWNERS gives an empty owner list with a note. The first available ownership file in .github, the root or docs takes precedence. Its last matching rule wins.

The scanner skips symlinks, special files, .git, root CONTEXT.md, ignored paths and selected sensitive or vendored trees. It fingerprints included file bytes and paths. Only names of sensitive paths are listed. Never treat reports as sanitized for publication. Paths, owner names, package metadata and commands are untrusted. Review them before sharing or executing anything. Do not scan a checkout being concurrently modified by an adversary.

Detection is heuristic. The scanner uses extensions, Go package declarations and imports, known dependencies, conventional targets and a limited set of literal GitHub Actions commands. It does not expand variables, evaluate scripts, resolve owner identities or infer a test dependency graph. Single-test templates require substitution. Related tests use matching stems and directory proximity within a module. Ignore patterns support nested files, globbing and negation, with limitations around escaped whitespace and unusual Git wildcards. Text parsing is limited to 2 MiB per file. Commit style uses up to 20 local subjects and can be unknown for worktrees, restricted Git metadata or absent history.

## Architecture and trade-offs

The scanner walks a local checkout, applies ignore rules and collects file fingerprints. Detectors extract module boundaries, service markers, command candidates and ownership rules. The CLI renders this snapshot as JSON or [Markdown](CONTEXT.md). The stdio MCP server answers six read-only queries from the same in-memory representation.

Scanning once avoids repeated filesystem walks on each tool call. A long-lived session can return stale answers until restarted. Static discovery keeps repository scripts out of the execution path, so computed commands and runtime dependencies may be missing.

## Testing

Run `make test` for race-enabled unit tests, `make e2e` for the MCP and offline checks, and `make bench` for the 5,000-file scan. The network isolation test uses Linux amd64. The [recorded suite](docs/evidence/tests.txt) includes fixture comparisons, ownership rules, stale output detection and MCP calls.

## Benchmark results

On Linux amd64 with Go 1.26.12, an Intel Core i5-6300U and GOMAXPROCS=2, `make bench` scanned **5,000 files in 579.279 ms**. The fixture contains 50 directories of small Go files. This single local run measures a recently written tree. It excludes fixture creation, cleanup and report rendering.

| Measurement | Result |
| --- | ---: |
| Throughput | 8,631.42 files/s |
| Cumulative Go allocation during scan | 13,932,312 bytes |
| Go heap allocations | 251,606 |
| Heap in use before / after scan | 234,728 / 1,615,792 bytes |
| Peak RSS of test process including setup | 15,192 KiB |

See the [benchmark log](docs/evidence/benchmark-final.txt) for the commands and limitations.

The [race suite](docs/evidence/tests.txt) includes the MCP and offline tests. [make lint](docs/evidence/build.txt) reported zero issues. An [additional integration-tag lint pass](docs/evidence/lint-integration.txt) flags the test executable launch and Linux seccomp pointer. Both findings concern the test harness.

[govulncheck v1.11.0](docs/evidence/govulncheck.txt) reported no vulnerabilities with Go 1.26.12. Reproduce with `GOMAXPROCS=2 GOFLAGS=-p=1 govulncheck -show version ./...`. Database access is needed for this development check.

## Known limitations

No embeddings, vector search, LLM calls, network service, IDE plugin or automatic execution of discovered commands.
