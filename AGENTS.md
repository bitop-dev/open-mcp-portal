# Agent notes

For setup, see [the handoff](docs/agent-handoff.md#start-here). Follow [contributing](CONTRIBUTING.md).
Check [current work](docs/status.md) against GitHub before resuming a release.
Only the main thread allocates decisions and migrations, integrates changes or releases.
Do not infer approval for v1.0.0.

- Keep development services on 8088 and 8091–8093 running and leave those ports free.
  Build to a scratch path instead of overwriting `bin/`.
- Never stop or remove compose Postgres or its volume. Never migrate or test against `omp`.
  Tests create isolated databases via `OMP_TEST_DATABASE_URL`.
- Append migrations and preserve previous-release compatibility. Change `TestMCPQueryBudget`
  only for intentional query changes.
- Run focused tests while editing, then `make verify` with Postgres up. For changes under
  `deploy/` or `.github/`, also run `make k8s-validate` and `make actionlint`.
  Report skipped checks and browser coverage.
- Before delegating, follow [worker isolation and reuse](docs/agent-handoff.md#delegation).
  Before tagging, follow [release safeguards](docs/agent-handoff.md#release-safeguards).
