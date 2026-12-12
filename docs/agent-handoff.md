# Agent handoff

## Start here

1. Check `git status`, the target branch and the current batch in [status](status.md).
   Confirm the release and tag against GitHub before resuming release work. Preserve active
   changes, completed suite logs and compatibility fixtures with their matching keys.
2. Read [agent notes](../AGENTS.md) and [contributing](../CONTRIBUTING.md). Check the
   [implementation order](implementation-order.md) for dependencies. Leave parked branches
   alone unless explicitly requested.
3. Git transfers source, migrations, generated contracts, tests and docs—not `.env`, encryption/signing keys,
   provider credentials or the existing development database. Use the documented fresh-instance setup or
   explicitly arrange a secure, consistent database-and-keys transfer. Never reset/reseed the old database,
   regenerate keys for its encrypted records, or run feature tests/migrations against database `omp`.
4. Use Go 1.26.10+, Node 22+, Docker, Python 3 and sqlc 1.31.1. Run `npm ci` in `web/`. Build scratch binaries
   outside `bin/`; an existing development instance may own ports 8088/8091/8092/8093.

## Delegation

- **Execution mode.** The main thread owns coordination, review, integration and releases. The owner has explicitly
  re-authorized parallel Boat/Codex coding agents for bounded development issues. Give each writer an isolated
  sandbox/checkout, only the required model credentials, and a narrow task; never forward production or infrastructure
  credentials. Agents must not spawn further agents, push, merge or publish unless separately authorized. Review actual
  diffs and completed test evidence before integrating, then validate the merged tree. This supersedes older
  main-thread-only handoff notes; it does not authorize arbitrary providers or unbounded fan-out.
- **Reusable Boat workers.** Keep newly created coding sandboxes up after assignments and artifact export; the owner
  wants to reuse them for future issues. Do not automatically stop or delete them. Record and share their names when
  created, then use clean per-issue branches and fresh conversations with one writer per sandbox. Make provider expiry,
  idle-stop and plan limits explicit rather than silently losing a reusable worker; stop only on the owner's request
  or a genuine safety incident, with an explanation.

## Release safeguards

- **Release lessons (v0.14.0, v0.15.x).** Run frozen-candidate validation in a dedicated worktree (never switch
  branches in a checkout a run is using), set `GOTMPDIR` on disk (`/tmp` is a small shared tmpfs), run the Kubernetes
  smoke/upgrade/load gates before tagging (they caught a multi-replica migration deadlock), and Trivy-scan a locally
  built image before tagging (a new upstream CVE failed v0.15.0's publication after the tag). Tags are immutable: a
  failed publication becomes an unpublished tag listed in scripts/previous-release.sh and a new patch version.

## Safety boundaries to retain

- The product is MCP-only. Keep normal clients/authentication/provider connections and outbound identity;
  do not restore external issuer trust or person impersonation (decision 81).
- Approval binds effective merged arguments, requester, origin, definition, rule/context and credential
  deadlines. Spend once at actual tool transport after a confirmed commit; never automatically replay a
  consumed authorization. `used` is not proof of upstream success. See [tool approvals](tool-approvals.md).
- Release approval transaction locks before network I/O. Ordinary no-rule admission uses read-only snapshots.
  Keep the conservative governed fence and production autovacuum; contention must fail closed, not authorize.
- Provider refresh claims a lease before exchanging tokens outside the row lock. Persist rotating
  refresh credentials before publishing cache entries. Transaction-scoped dependency reads must
  use the scoped transaction capability, not recursively acquire a pool connection. Scope closure must cancel
  and drain before ordinary transaction SQL resumes; detached/late dials must not use a closed transaction or
  fall back to the pool. Checked policy failures must refuse public as well as private destinations.
- Access-request stewardship is not general admin or MCP access. Decisions recheck active requester/reviewer,
  current administered-team authority and gateway opt-in under transaction locks, never synthetic admin actors.
  Temporary-grant transport checks wrap approval consumption and recheck authoritative database time after
  commit; clock-read failure refuses dispatch. No pool connection/lock survives into network I/O. Keep
  spent-authorization/no-replay semantics even when a post-commit deadline check prevents the actual send.
- Preserve live linked-provider endpoint matching, requester/reviewer separation, private previews/notices,
  and least-privilege runtime grants. Historical schema compatibility does not imply old-image enforcement;
  drain pre-v0.5 images before enabling approval rules, and pre-v0.6 serving/background-worker replicas
  before enabling access requests or expiring grants. New server protection also requires draining older
  serving/background-worker replicas before relying on it; expanded-schema compatibility is not enforcement.
  Use the new rotation utility for new ciphertext fields. Failover permits only independently entered
  none/static credentials with no provider/TLS state: primary plus at most two ordered extras, three total
  iterations and fresh actual-URL identity/definition parity. Governed/NoReplay is primary-only even after
  failed negotiation; never restore/transfer a spent receipt. New-origin values must be entered again.
  Drain pre-v0.8 serving/workers before relying on endpoint policy, review, health or new-column rotation.

## Code and checks

- Approvals: `internal/approvals/`, `internal/mcpgw/approvals.go`, `internal/httpapi/approvals.go`,
  `web/src/pages/approvals/`; design: [tool-approvals.md](tool-approvals.md).
- Refresh patch: `internal/store/endpoint_reads.go`, `internal/providers/endpoint.go`, refresh callers in
  `runtime.go`, `narrow.go`, `service_runtime.go`; `internal/registry/networks.go` and upstream checked policy.
  `internal/httpapi/service_connections_pool_integration_test.go` proves one-connection/two-handler success
  and fail-closed negative controls. Scope-lifetime, SQL-error, linked-client and cache-isolation tests accompany it.
- Access requests/expiry: `internal/gateways/access_request*.go`, `grant_insert.go`, `grant_expiry.go`,
  `internal/mcpgw/grant_expiry.go`, `internal/httpapi/access_requests.go`, `internal/notify/access_requests.go`,
  `web/src/pages/access-requests/`. Keep the response-schema regression and duplicate-email identity test.
- Upstream protection: `internal/limits/server.go`, `internal/upstream/{protection,retry,forward}.go`,
  `internal/mcpgw/server_protection.go` and the server settings UI. Keep fresh per-attempt authority/quota,
  admission before spending/SSE, original timeout, NoReplay/continuation/progress exclusions, bounded state
  and before-dispatch/prior-attempt recording proofs. Read503 is not evidence of no remote effect.
- Follow all contribution gates. Use `GOFLAGS='-p=2'`, mandatory PostgreSQL (`OMP_TEST_REQUIRE_DB=1`) and
  actual legacy/split logins (`OMP_TEST_SPLIT_ROLES=0` and `1`) on an owned disposable PostgreSQL container.
  `make test-ci` keeps every test and the race detector with a bounded 20-minute per-package timeout.
  Generation, lint/build, web checks, Kubernetes validation and actionlint are required as applicable.
- The previous machine hit missing files in its shared Go compiler cache; an owned isolated `GOCACHE` was
  used for verification. Do not disable vet/race checks or clean another session's cache to work around that.

## What remains separate

Issues #13–#20 require actual independent review/client/provider/channel/pilot evidence. Fake OAuth/MCP fixtures
and agent reviews do not close those. Broader load, restore/ingress/OIDC deployment validation, wall-clock
refresh/expiry and whole-product accessibility acceptance remain separate; no production deployment is implied.
