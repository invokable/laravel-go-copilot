# laravel-go-copilot

GitHub Copilot as an AI text and classification provider for
[Laravel for Go](https://laravel.com/go), built on the
[official Copilot SDK for Go](https://github.com/microsoft/copilot-sdk).
Select it with `AI_PROVIDER=copilot` and use the usual Laravel AI API:
text generation, streaming, and tool calls (executed by the Laravel
agent loop, not inside the Copilot session). Classification
(boolean / choice / score questions, via the sessionless
`decisions.ask`) is selected with
`AI_CLASSIFICATION_PROVIDER=copilot`; one registration serves both.

Usage consumes your Copilot subscription's AI credits, the same pool
as the Copilot CLI. There is no API key; authentication is a GitHub
token or the Copilot CLI login.

## Installation

```shell
go get github.com/invokable/laravel-go-copilot
```

The Copilot runtime is not downloaded automatically. Before building
your application, bundle it into your main package (once per module,
then before each build):

```shell
go get -tool github.com/microsoft/copilot-sdk/go/v2/cmd/bundler
go tool bundler
```

Alternatively, point `COPILOT_CLI_PATH` at an installed Copilot CLI
executable. The SDK does not look for `copilot` on `PATH`; without one
of these, the first request fails with a "runtime unavailable" error.

List the package in `bootstrap/app.go`:

```go
package bootstrap

import (
	"github.com/invokable/laravel-go-copilot"

	laravel "go.laravel.com"
)

func Options() laravel.Options {
	return laravel.Options{
		Packages: []laravel.Package{copilot.New()},

		// ...
	}
}
```

Then set `AI_PROVIDER=copilot` in `.env` (and
`AI_CLASSIFICATION_PROVIDER=copilot` for classification).

## Configuration

| Environment variable | Meaning | Default |
| --- | --- | --- |
| `COPILOT_GITHUB_TOKEN` | Explicit GitHub token | ambient auth (`GH_TOKEN`, `GITHUB_TOKEN`, CLI login, `gh auth`) |
| `COPILOT_MODEL` | Balanced / default tier model | `auto` |
| `COPILOT_MODEL_CHEAPEST` | Cheapest tier model | `gpt-6-luna` |
| `COPILOT_MODEL_SMARTEST` | Smartest tier model | `gpt-6.2-astra` |
| `COPILOT_CLASSIFICATION_MODEL` | Default decision model | `gpt-6-luna-decisions` |
| `COPILOT_CONNECTION` | `stdio`, `inprocess`, or `tcp` | `stdio` |
| `COPILOT_BASE_DIRECTORY` | Runtime session state directory | under the OS temp directory |
| `COPILOT_TCP_HOST` / `COPILOT_TCP_PORT` | Runtime address for `tcp` | `127.0.0.1` / — |
| `COPILOT_CLI_PATH` | Runtime executable (read by the SDK) | bundled runtime |

Options can also be set in code: `copilot.New(copilot.WithToken(...),
copilot.WithConnection(copilot.ConnectionInProcess),
copilot.WithModels(...))`. Code options take precedence over the
environment.

The default `stdio` connection spawns the runtime as a child process,
so a runtime crash cannot take the application down. `inprocess`
loads the runtime library into the application process (the official
SDK default) with no crash isolation. `tcp` connects to a runtime you
run yourself.

## How it works

Each Laravel model step runs in a disposable Copilot session
(`ModeEmpty`, only your tools exposed). The conversation history —
including tool results — is passed on every step, so the Laravel loop
stays the source of truth. Tool calls end the turn and are returned
for the Laravel loop to execute and approve; nothing runs inside the
session.

Notes and current limitations:

- Every step carries the runtime's system prompt (roughly 3k input
  tokens) plus the full history, so token usage is higher than a
  direct API provider.
- `ToolChoiceRequired` / named tool choice is expressed as an
  instruction; the runtime has no hard forcing, so a step can still
  come back without a tool call.
- Attachments and provider-hosted tools (web search, etc.) are
  rejected with an explicit error.
- Temperature, top-p, seed, and stop sequences are not supported by
  the runtime and are ignored. Reasoning effort and structured
  output schemas are passed through.
- Classification attachments are not supported and are rejected
  with an explicit error. A question the decision model refuses is
  omitted from the answers, so check for missing keys. Provider
  options `selectionId`, `gitHubToken`, and `purpose` are forwarded
  to `decisions.ask`; headers have no counterpart and are ignored.

## Development

```shell
gofmt -l .
go vet ./...
go test ./...
```

Tests use a fake runner and never touch a real runtime. Integration
tests are behind the `integration` build tag, run manually, and
consume AI credits:

```shell
COPILOT_CLI_PATH=/path/to/copilot go test -tags integration -run Integration -v
```

## License

MIT
