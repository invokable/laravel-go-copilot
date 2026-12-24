// Package copilot adds GitHub Copilot as an AI text and
// classification provider for a Laravel for Go application, built on
// the official Copilot SDK for Go
// (github.com/microsoft/copilot-sdk/go/v2).
//
// Install it in bootstrap/app.go:
//
//	laravel.Options{
//		Packages: []laravel.Package{copilot.New()},
//		// ...
//	}
//
// Then select it with AI_PROVIDER=copilot for text generation and
// AI_CLASSIFICATION_PROVIDER=copilot for classification; one
// registration serves both. Authentication uses a GitHub
// token (COPILOT_GITHUB_TOKEN) or the Copilot CLI login, not an API key,
// and usage consumes the Copilot subscription's AI credits, the same
// pool as the Copilot CLI.
//
// The application must bundle the Copilot runtime before building; see
// the README for the bundler step and the COPILOT_CLI_PATH alternative.
package copilot

import (
	"os"
	"path/filepath"

	laravel "go.laravel.com"
)

// Connection selects how the provider reaches the Copilot runtime.
type Connection string

const (
	// ConnectionStdio spawns the runtime as a child process. It is the
	// default: a runtime crash cannot take the application down with it.
	ConnectionStdio Connection = "stdio"
	// ConnectionInProcess loads the runtime library into the application
	// process (the official SDK default). There is no crash isolation.
	ConnectionInProcess Connection = "inprocess"
	// ConnectionTCP connects to an already-running runtime over TCP.
	// Set TCPHost and TCPPort (or COPILOT_TCP_HOST / COPILOT_TCP_PORT).
	ConnectionTCP Connection = "tcp"
)

// Options configures the package. The zero value reads everything from
// the environment; fields set here take precedence.
type Options struct {
	// Token is an explicit GitHub token. Empty uses
	// COPILOT_GITHUB_TOKEN, then the SDK's ambient authentication
	// (GH_TOKEN, GITHUB_TOKEN, Copilot CLI login, gh auth).
	Token string
	// Connection selects the runtime transport. Empty uses
	// COPILOT_CONNECTION, then stdio.
	Connection Connection
	// BaseDirectory holds runtime session state for owned runtimes
	// (stdio and in-process). Empty uses COPILOT_BASE_DIRECTORY, then a
	// directory under the OS temp directory.
	BaseDirectory string
	// CLIPath is the runtime executable for the stdio connection. Empty
	// uses the bundled runtime; COPILOT_CLI_PATH is honored by the SDK
	// itself when this is empty.
	CLIPath string
	// TCPHost and TCPPort address the runtime for the TCP connection.
	TCPHost string
	TCPPort int
	// Model, CheapestModel, and SmartestModel override the model IDs
	// for the balanced/default, cheapest, and smartest tiers.
	Model         string
	CheapestModel string
	SmartestModel string
	// ClassificationModel is the default decision model. Empty uses
	// COPILOT_CLASSIFICATION_MODEL, then gpt-6-luna-decisions.
	ClassificationModel string
}

// Option configures the package; see the With* functions.
type Option func(*Options)

// WithToken sets an explicit GitHub token.
func WithToken(token string) Option { return func(o *Options) { o.Token = token } }

// WithConnection selects the runtime transport.
func WithConnection(c Connection) Option { return func(o *Options) { o.Connection = c } }

// WithBaseDirectory sets the runtime state directory.
func WithBaseDirectory(dir string) Option { return func(o *Options) { o.BaseDirectory = dir } }

// WithCLIPath sets the runtime executable for the stdio connection.
func WithCLIPath(path string) Option { return func(o *Options) { o.CLIPath = path } }

// WithModels overrides the tier model IDs. Empty values keep the
// environment or built-in defaults.
func WithModels(model, cheapest, smartest string) Option {
	return func(o *Options) {
		o.Model, o.CheapestModel, o.SmartestModel = model, cheapest, smartest
	}
}

// WithClassificationModel overrides the default decision model.
func WithClassificationModel(model string) Option {
	return func(o *Options) { o.ClassificationModel = model }
}

// Package registers the Copilot AI provider. Install it with
// laravel.Options.Packages.
type Package struct {
	options Options
}

// New returns the package.
func New(opts ...Option) *Package {
	p := &Package{}
	for _, opt := range opts {
		opt(&p.options)
	}
	return p
}

// Register installs the provider as "copilot" in an application. A
// provider the application registers under the same name replaces it.
func (p *Package) Register(app *laravel.Registrar) error {
	env := app.Env()
	o := p.options
	if o.Token == "" {
		o.Token = env.String("COPILOT_GITHUB_TOKEN")
	}
	if o.Connection == "" {
		o.Connection = Connection(env.String("COPILOT_CONNECTION", string(ConnectionStdio)))
	}
	if o.BaseDirectory == "" {
		o.BaseDirectory = env.String("COPILOT_BASE_DIRECTORY",
			filepath.Join(os.TempDir(), "laravel-go-copilot"))
	}
	if o.TCPHost == "" {
		o.TCPHost = env.String("COPILOT_TCP_HOST", "127.0.0.1")
	}
	if o.TCPPort == 0 {
		o.TCPPort = env.Int("COPILOT_TCP_PORT")
	}
	if o.Model == "" {
		o.Model = env.String("COPILOT_MODEL", "auto")
	}
	if o.CheapestModel == "" {
		o.CheapestModel = env.String("COPILOT_MODEL_CHEAPEST", "gpt-6-luna")
	}
	if o.SmartestModel == "" {
		o.SmartestModel = env.String("COPILOT_MODEL_SMARTEST", "gpt-6.2-astra")
	}
	if o.ClassificationModel == "" {
		o.ClassificationModel = env.String("COPILOT_CLASSIFICATION_MODEL", "gpt-6-luna-decisions")
	}
	app.AIProvider("copilot", &provider{options: o, runner: newSDKRunner(o)})
	return nil
}
