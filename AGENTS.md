# AGENTS.md

Rules for each executor who changes code in this repository.
An executor is a person or AI model that implements an assigned change.
Read this page before the task scope. Then read the task scope.

> 以暗猜接口为耻，以认真查阅为荣
> 以模糊执行为耻，以寻求确认为荣
> 以盲想业务为耻，以人类确认为荣
> 以创造接口为耻，以复用现有为荣
> 以跳过验证为耻，以主动测试为荣
> 以破坏架构为耻，以遵循规范为荣
> 以假装理解为耻，以诚实无知为荣
> 以盲目修改为耻，以谨慎重构为荣

The motto is a summary. The sections below give the rules.
Ask for confirmation only in the conditions of section 9.

## 1 Authority

The [Documentation Index](docs/README.md) gives the order of document authority.
This page adds code rules. It does not change product requirements.
If a task scope conflicts with this page, stop. Report the conflict to the coordinator.
Do not select one of the two rules yourself.

## 2 Required Reading

Read only the documents that apply to your task scope.
You do not need to read every document in full before you start.

| Document | Read it for |
|---|---|
| [Whitepaper](docs/whitepaper.md) | Product requirements. |
| [System Architecture](docs/architecture.md) | Domain responsibilities, enforced dependencies, model gateway, events, and test layers. |
| [Project Status](docs/status.md) | Implemented functions, targets, and gaps. |
| [Development Workflow](docs/tasks/process.md) | Checks, review, merge, and release. |
| [Writing Guide](docs/writing-guide.md) | Terms and English documentation rules. |
| [Service Reference](docs/memory-service.md) | HTTP interfaces and code paths. |

Historical task records do not assign current work.

## 3 Commands

```sh
make fmt
make check
PCAS_TEST_DATABASE_URL='postgres://...' make test-integration
cd web && npm run lint && npm run type-check && npm run build
```

Install the reviewed hooks with `scripts/install-git-hooks.sh` in each clone.
Use a GitHub noreply address for both Git identities.
Run `make fmt` and `make check` before each Git commit.
`make check` builds `bin/pcas` and `bin/pcas-ops` and runs boundary and Go file-budget tests.
Go unit tests and PostgreSQL integration tests require no Python runtime.
Run `python3 scripts/privacy_guard.py --staged` after staging.
If you change `internal/postgres`, run `make test-integration`.
The test database must support pgvector.
If you change `web/`, run the three frontend commands (`npm run lint` also checks file line budgets).
If you do not run a check, write that in the PR. Give the reason.

## 4 Code Map

See [System Architecture](docs/architecture.md) and [Service Reference](docs/memory-service.md) for detailed behavior, migrations, and endpoint lists.

| Location | Contents |
|---|---|
| `cmd/pcas` | Service entry point. |
| `cmd/pcas-ops` | Host release, concurrent backup, rollback, live smoke-check, and local free-port CLI. Production containers do not include it. |
| `cmd/pcas-eval` | Go evaluation, benchmark, harvest, and self-contained production-copy replay tools. Production does not use them. |
| `cmd/pcas-chatgpt-login`, `cmd/pcas-rejudge`, `cmd/pcas-reorganize` | Standalone ChatGPT sign-in helper and explicit maintenance queueing CLIs. |
| `internal/app` | Application composition, gateway wiring, stage limits, the event-response table (`responses.go`), and architecture boundary tests (`boundaries_test.go`). |
| `internal/modelcall`, `internal/modelcall/jobcall`, `internal/modelcall/stagecall` | Unified model gateway for generation, embeddings, multimodal embeddings, vision, transcription, decisions, probes, and web search, plus provider boundary tests (`provider_boundary_test.go`). |
| `internal/prompts` | Embedded prompt instructions, tool catalogs, and output schemas (`go:embed`) with content hashes. |
| `internal/ai`, `internal/ai/siwc` | Provider adapters, model catalog and routing, prompt-cache accounting, rate-limit and quota governance, transcription, multi-turn tool runtime, and search providers. |
| `internal/memory`, `internal/workspace` | Shared vocabulary types, memory and workspace contracts, and core ontology auditing. |
| `internal/workspace/*` | Workspace domain packages outside storage: `secretary`, `deputy`, `butler`, `teamtools`, `graphintel`, `persona`, `roles`, `orders`, `dossier`, `effort`, `topicproject`, `projecthandover`, `memorypolicy`, `ontology`, `selfmemory`, `dream`, `curiosity`, `skins`, `versioning`, `signals`, `itemcommand`, `command`, `settings`, `reminder`, `activity`, `erasure`, and `access`. |
| `internal/currentstate/*` | Current-state domain packages outside storage: `datereview`, `handover`, and `schedule`. |
| `internal/interpretation/*` | Memory interpretation domain packages outside storage: `aliasscan`, `comparison`, `organize`, `extraction`, and `claim`. |
| `internal/input/*` | Input parsing domain packages outside storage: `attachment`, `voice`, and `projectfile`. |
| `internal/contextbuilder`, `internal/retrieval` | Context serialization and shared readers (`reader/`) for model input, recall orchestration, vector indexing, and source excerpts. |
| `internal/connectors`, `internal/telegram`, `internal/notify` | External connectors (Google OAuth, Gmail, Calendar, read-only X sync, native/generic imports, signal policy, and transport guards), Telegram bot and HTML formatter (`tghtml`), and notifications. |
| `internal/httpapi`, `internal/mcp` | [HTTP interfaces](docs/memory-service.md#2-http-interfaces) under `/v1` and the stateless drawer-scoped local MCP server. |
| `internal/postgres`, `internal/postgres/*`, `internal/postgres/migrations` | PostgreSQL storage packages over `internal/postgres/kernel`, SQL migrations, the job queue, and schedulers. Storage makes no model calls and holds no prompt instructions. |
| `internal/worker`, `internal/blob`, `internal/config`, `internal/diagnostics`, `internal/testsupport` | Background worker coordination, file blob storage, configuration loading, credential sanitization, and shared integration test fixtures. |
| `web/` | React 19, TypeScript, and Vite 7 frontend: Home, `/t/:id`, `/library`, `/observe`, `/observe/trace`, `/settings`, and `/inputs`. Legacy URL normalization lives in `web/src/routes/canonical.ts`. Run Playwright with `env -u DISPLAY`. |

Boundary tests in `internal/app/boundaries_test.go`, `internal/modelcall/provider_boundary_test.go`, and `web/scripts/check-file-budgets.mjs` enforce package dependencies, gateway paths, prompt references, table ownership, owner-safe views, and file line budgets.

## 5 Before You Write Code

Before you add a function, type, constant, or SQL query, search the repository.
If a suitable one exists, use it.
If you do not use an existing one, give the reason in the PR.

Before you call a function, read its definition and its callers.
Do not use the name to guess its writes, errors, or side effects.

Before you use a database table, read its migration.
Do not use column names to guess constraints or meaning.

If the business meaning is not in a current document, ask the coordinator.
Do not invent the meaning.

## 6 Architecture Guardrails

Automated boundary tests enforce these rules on every commit.
If a task needs an exception, stop and ask the coordinator.

1. Model call paths. Submit production generation, embedding, multimodal, vision, transcription, decision, connectivity probe, and web search calls only through `internal/modelcall` (`Gateway`, `jobcall`, or `stagecall`).
   Do not call `internal/ai` or `internal/ai/siwc` network operations directly from domains, channels, HTTP handlers, or storage.
2. Prompt forms. Store production instructions, tool catalogs, and output schemas in `internal/prompts` using `go:embed`.
   Reference every `.txt` and `.json` file in `internal/prompts` from production code.
   Do not import `internal/prompts` from `internal/postgres` or assemble instruction prose inside workflows.
3. Activity, log, and usage tables. Use `model_calls`, `action_log`, `activity`, `model_usage`, `background_stage_events`, and `recorded_events` when possible.
   Do not create a new table for this purpose without an approved migration scope.
   Keep `model_calls`, `model_call_payloads`, and `background_model_results` within `callstore` and its declared read or cleanup consumers.
4. Domain and storage separation. Put business rules, workflow decisions, `workspace.ContentHash` checks, and new user-facing or model-facing sentences in domain packages outside `internal/postgres`.
   Do not import `internal/postgres` or `pgx` from domain or adapter packages.
   Keep `internal/postgres/kernel` limited to shared vocabulary imports.
   Keep `work_items` writes inside `internal/postgres/itemstore`.
   Keep SQL, locks, leases, and transactions in the corresponding storage package under `internal/postgres/`.
5. Owner-safe memory views. Read memory records in `internal/postgres` through owner-safe or self views by default.
   Do not query `memory_records` or `memory_text` directly outside the declared indexing and erasure paths.
6. File line budgets. Keep each non-test `.go` file under `cmd/` and `internal/` at or below 900 lines.
   Keep each non-test `.ts` or `.tsx` file under `web/src/` at or below 900 lines, and each `.css` file at or below 1200 lines.
7. Public repository privacy. Keep personal records out of this public repository.
   Follow the [publication checks](docs/tasks/process.md#10-publication-checks) before each commit and push.
   Use synthetic fixtures in code, prompt examples, tests, documentation, and evaluation evidence.
   Never copy a private record into a public regression test or a tracked list of blocked terms.
   Keep real names, handles, personal domains, identifiers, and quotations out of Git metadata and PR discussions.
   Keep raw model input, replies, network traces, and screenshots outside Git and public CI artifacts.
   If a check blocks a change, replace the sensitive content and check the full outgoing range again.

## 7 Tests

Name each test file and test function for the behavior that it checks.
Example: `undo_after_edit_test.go` and `TestUndoRestoresTitleAfterEdit`.
Do not use phase, batch, or task codes in new test names.
Examples of such codes: `phase2_5_b2_`, `p3_`, `r1_`, and `stabilization_`.

When you change an existing coded test file, move its tests to behavior-named files.
Do not rename files that your task does not change.

Test behavior, not implementation.
Do not assert the wording of prompt instructions.
Exception: output schemas keep their exact structure and field order. Workflow section 4 gives this rule.

If a refactor causes a test failure, identify the cause.
If behavior changed, repair the code or report the finding.
If only the implementation changed, you can delete the test. List each deleted test in the PR.
Do not change an expected value only to make a test pass.

Do not keep a copy of an earlier implementation in test code.
A task scope can request a temporary copy. Then write its removal condition at the top of the file.

## 8 Pull Requests

Write Git commit messages in English.
Start each message with `feat:`, `fix:`, `docs:`, `refactor:`, or `test:`.
Describe the behavior that changed, not the function name.
Example: `fix: a check-only turn skips close_date instead of failing the whole turn`.

Make one change in each PR.
Workflow section 5 gives the PR contents. Use these headings:

```markdown
## Behavior
The final behavior and the implementation effect.

## Checks run
Each check. Real-model or data-copy checks and their observed results.

## Checks not run
Each check that you did not run, and the reason.

## Uncertain
Each judgment, business meaning, or affected function that you are not sure about.
Write "None" if there is nothing.
```

If you are not sure about a statement, write that you are not sure.
Do not write it as a conclusion.

If you change behavior that the user can see, update the current document in the same PR.

## 9 Stop and Ask

Stop and ask the coordinator in these conditions:

- The task scope conflicts with this page or a current specification.
- The task needs an exception to section 6.
- The task changes model input or an output schema. Workflow section 3 requires a real-model check first.
- The task needs a database migration.
- The task deletes or overwrites data, and undo cannot restore it.
- Two repairs of the same defect failed. Collect the real prompt and raw output before a third attempt.

In other conditions, complete the task scope. Do not stop for routine choices.

## 10 Workspace & Worktree Discipline

Follow one consistent workspace layout on the host so every executor reads the exact same `AGENTS.md` and `PLAN.md`:

1. **Canonical workspace**: `/root/PCAS` is the single permanent PCAS repository on the host. Use `/root/PCAS` directly for single-task work, syncing `main`, and running `bin/pcas-ops` releases.
2. **Disposable parallel worktrees**: If another agent or session is actively editing `/root/PCAS`, isolate parallel work with a temporary `git worktree` created under `/tmp/pcas-wt/<task-name>` (and scheduled read-only jobs under `/var/tmp/pcas-nightly/worktree`). Never create long-lived clones or worktrees directly under `/root/`.
3. **Clean up immediately after merge**: As soon as a worktree's PR is merged into `main`, delete it with `git -C /root/PCAS worktree remove <path>` and prune merged local branches so stale checkouts never accumulate.
4. **Commit shared rules and plans promptly**: Keep `AGENTS.md` and `PLAN.md` changes committed on `main` (never leave long-lived uncommitted edits in `/root/PCAS`) so every new session and temporary worktree inherits the latest rules automatically.
5. **Never rewrite published branches**: Never force-push, rebase, or amend a branch that has already been pushed to `origin` (the `privacy (push)` CI check requires the prior pushed commit to remain reachable). Use normal forward commits and `git merge origin/main` if syncing is needed.
