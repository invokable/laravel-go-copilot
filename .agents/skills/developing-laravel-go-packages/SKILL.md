---
name: developing-laravel-go-packages
description: Develops Laravel for Go packages (social-login providers, notification channels, AI providers, and other framework extensions) using the installed framework's bundled Markdown documentation. Use when adding or changing a provider, channel, or driver, registering a package with the framework, or using any framework API (HTTP client, configuration, queues, testing fakes) from package code.
---

# Developing Laravel for Go Packages

This repository is a package, not an application. It extends Laravel for Go with providers, channels, or drivers that applications register. There are no handlers, models, or migrations here—do not import application patterns into package code.

## 1. Consult the Installed Framework Docs First

The `go.laravel.com` module bundles the complete Markdown documentation for the exact version this package depends on. Always check the relevant guide before using or changing a framework API—never guess from Laravel PHP or other Go frameworks, and never start by reading the framework's source code.

Locate the docs directory for this project:

```sh
.agents/skills/developing-laravel-go-packages/scripts/docs-path.sh
```

Start with `<docs>/documentation.md` for the full table of contents, or open the guide you need directly. The guides package work uses most:

| Topic | Guide |
| --- | --- |
| Writing and registering packages | `packages.md` |
| Social login providers | `social-login.md` |
| Notification channels, queued notifications | `notifications.md`, `queues.md` |
| AI providers, tools, streaming, classification | `ai.md` |
| HTTP client | `http-client.md` |
| Configuration, services, context | `configuration.md`, `services.md`, `context.md` |
| Validation & errors | `validation.md`, `errors.md` |
| Localization | `localization.md` |
| Testing, fakes | `testing.md` |

Every other guide is reachable from `documentation.md`. If a topic is not in the table above, look it up there before concluding it is undocumented.

### Where to look, in order

1. **This repository's `AGENTS.md`** — repository-specific rules and which guide is primary here.
2. **The bundled docs** (above) — they match the pinned dependency version exactly, so they are the source of truth for framework APIs.
3. **The Japanese documentation at kawax.biz** (`https://kawax.biz/jp/go/`, same slugs as the bundled guides, e.g. `https://kawax.biz/jp/go/http-client`) — the complete documentation in Japanese. Useful for reading in Japanese or getting the overall picture. It may reflect a newer release than the pinned dependency; if it disagrees with the bundled docs, the bundled docs win, and note the discrepancy in the pull request description.
4. **The framework repository's `docs/` on the `0.x` branch** — only to check what an unreleased version will change. Do not implement against unreleased APIs unless the issue explicitly says to.
5. **This repository's existing code** — the sibling provider/channel/driver next to the one you are adding. Follow its shape rather than introducing a second way to do the same job.
6. **The external service's official documentation** — for provider/channel specifications and limits (endpoints, scopes, character limits). Limits come from the official values, never from memory or a summary.
7. **Dependency source code is a last resort.** Read it only to confirm a type signature or internal behavior the docs do not cover. For example, how to use the HTTP client is in `docs/http-client.md`—read that before opening the client implementation in the module cache. If you do read dependency source, record in the pull request description which file you checked, what you confirmed, and why the docs were not enough. Do not copy internal implementation patterns into package code.

## 2. Package Conventions

- One provider/channel/driver per file at the repository root, named after it (`{name}.go`), registered through the package's registration type (`Providers`/`Channels` struct, `New()` defaults, `Register`). Follow the sibling files for registration, naming, and test shape.
- Do not add new external dependencies as a rule. The framework module and the standard library cover HTTP, JSON, and validation; if a dependency seems necessary, justify it in the pull request description first. (A package whose whole purpose is wrapping an official SDK is the documented exception—see `AGENTS.md`.)
- Messages and payloads that pass through queues must be serializable. Anything stored in a queued message is persisted—including header values—so treat message fields as stored data, not secrets. Add `json` tags on decoded structs.
- Split payload/profile conversion into testable functions, and cover them with unit tests. Where the framework provides a fake for the surface you extend (see `testing.md`), test through the fake as well.
- Pass `context.Context` first to functions that do I/O or read the application scope, and wrap errors with `fmt.Errorf("...: %w", err)` below the registration layer.
- Name types with domain nouns and operations with verbs; avoid catch-all `helpers`/`common`/`utils` packages. Comments are for non-obvious *why* only (an external API quirk, a subtle invariant), one concise line.

## 3. Security & Limits

- Authentication is not authorization, and validation is not authorization. A provider that proves who a user is does not decide what they may do.
- Never log secrets: tokens, client secrets, authorization headers, or URLs that embed them. Redact URLs before logging, following the existing channels.
- Read environment variables through `app.Env()` at registration time, not scattered `os.Getenv` reads. Credentials follow the `{PROVIDER}_CLIENT_ID` / `{PROVIDER}_CLIENT_SECRET` or `{CHANNEL}_...` naming in `AGENTS.md`, and missing configuration surfaces as a send-time error, matching the existing code.
- Check external service limits (character counts, payload sizes, rate limits) against the official documentation and validate before sending, in the same place the existing providers/channels validate. A limit copied from a summary or another SDK is a bug waiting to ship.
- Read the current time via `date.Now(ctx)` where the framework is in scope, so tests can control time.

## 4. Before Opening a Pull Request

- Run the same commands CI runs (see `AGENTS.md`): `gofmt -l .` (empty output), `go vet ./...`, `go test ./...`.
- In the pull request description, record specification decisions (endpoints, scopes, field mapping, environment variable names) with the official documentation URLs they came from, any bundled-vs-published docs discrepancy, and any dependency source you had to read and why.
- Update the README table (name, credentials/settings, limits, notes) for anything user-visible you added.
