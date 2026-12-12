// Command agent-usage-check reports AI agent rate limits for status bars and
// scripts. Configuration is the primary interface; the flags only select a
// config file, a provider, an output format and the detail report.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"agent-usage-check/internal/config"
	"agent-usage-check/internal/formatter"
	"agent-usage-check/internal/pathx"
	"agent-usage-check/internal/provider"
	"agent-usage-check/internal/resolver"
	"agent-usage-check/internal/resolver/file"
	"agent-usage-check/internal/resolver/text"
	"agent-usage-check/internal/secret"
	"agent-usage-check/internal/xdg"
)

// errUsage marks a usage problem that parseFlags has already printed.
var errUsage = errors.New("usage error")

// Seams for tests. Production always uses the real collaborators; they are variables
// only so a test can drive run() with a fake provider and check the wiring, which
// helper-level tests cannot reach.
var (
	buildProvider = build
	credentialSet = newCredentialSet
)

// options holds the flags that survived the move to a config-first design.
type options struct {
	configPath string
	provider   string
	format     string
	version    bool
}

func parseFlags(args []string) (options, error) {
	var opts options
	fs := flag.NewFlagSet("agent-usage-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	// Every default is the zero value on purpose: a non-empty value means the
	// user passed the flag, which is how the config file gets overridden.
	fs.StringVar(&opts.configPath, "config", "", "path to the configuration file (absolute)")
	fs.StringVar(&opts.provider, "provider", "", "provider to use: openai, agy or opencode-go")
	fs.StringVar(&opts.format, "format", "", "output format: json, simple, text or human (default)")
	fs.BoolVar(&opts.version, "version", false, "print the version and exit")

	if err := fs.Parse(args); err != nil {
		return options{}, err
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(fs.Output(), "agent-usage-check: unexpected argument %q\n", fs.Arg(0))
		return options{}, errUsage
	}
	return opts, nil
}

func main() {
	opts, err := parseFlags(os.Args[1:])
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		// Both flag diagnostics and usage errors are already on stderr.
		os.Exit(2)
	}
	if opts.version {
		fmt.Println("agent-usage-check", effectiveVersion())
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, opts, os.Stdout, os.Stderr); err != nil {
		// Fetch failures have already been reported on stderr by the emitter.
		if !errors.Is(err, formatter.ErrReported) {
			fmt.Fprintln(os.Stderr, "agent-usage-check:", err)
		}
		os.Exit(1)
	}
}

func run(ctx context.Context, opts options, stdout, stderr io.Writer) error {
	path, err := resolveConfigPath(opts.configPath)
	if err != nil {
		return err
	}

	creds, err := credentialSet()
	if err != nil {
		return err
	}

	cfg := config.Default()
	if err := loadConfig(path, &cfg, opts.configPath != ""); err != nil {
		return err
	}
	cfg.ApplyFlags(opts.provider, opts.format)

	client := provider.NewHTTPClient()
	if err := cfg.Validate(specNames(client), creds); err != nil {
		return err
	}

	spec, ok := lookupSpec(client, cfg.DefaultProvider)
	if !ok {
		return fmt.Errorf("unknown provider %q", cfg.DefaultProvider)
	}

	display := formatter.DisplayOptions{
		Format:        formatter.Format(cfg.Format),
		Mode:          cfg.Display.Mode,
		Reset:         cfg.Display.Reset,
		Icon:          cfg.IconFor(spec.Name),
		RemainingChar: cfg.Display.Chars.Remaining,
		UsedChar:      cfg.Display.Chars.Used,
		TextFormat:    cfg.Display.Format,
		TimeLayout:    cfg.Display.Time,
	}

	// Credential and constructor problems are configuration errors, not parse
	// errors: the output format is already known and valid, so they still produce
	// a machine-readable document on stdout.
	credential, err := resolveCredential(ctx, &cfg, spec, creds)
	if err != nil {
		return emitFailure(stdout, stderr, spec.Name, display, asConfigError(err))
	}

	impl, err := buildProvider(client, spec, &cfg, credential)
	if err != nil {
		return emitFailure(stdout, stderr, spec.Name, display, &provider.Status{
			Code: provider.StatusConfigError, Details: err.Error(),
		})
	}

	usage, fetchErr := impl.FetchUsage(ctx)
	status := provider.StatusFrom(fetchErr)

	if display.Format == formatter.FormatHuman && status.IsOK() {
		attachCredits(ctx, impl, usage)
	}

	return formatter.Emit(stdout, stderr, spec.Name, usage, status, display)
}

// resolveConfigPath picks the configuration file: an explicit absolute --config
// wins, otherwise the XDG location is used.
func resolveConfigPath(flagValue string) (string, error) {
	if flagValue != "" {
		if err := pathx.ValidateAbs(flagValue); err != nil {
			return "", fmt.Errorf("--config: %w", err)
		}
		return flagValue, nil
	}
	path, err := xdg.ConfigFile()
	if err != nil {
		return "", fmt.Errorf("--config: %w", err)
	}
	return path, nil
}

// loadConfig reads the file over the defaults. A missing file is fine unless the
// user asked for that exact path.
func loadConfig(path string, cfg *config.Config, required bool) error {
	err := config.Load(path, cfg)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrNotExist):
		if required {
			return fmt.Errorf("--config: %w", err)
		}
		return nil
	}
	return err
}

// attachCredits fetches reload tokens, which only the human report shows. It keeps
// the extra request in one place, and a failure leaves Credits nil so the report
// omits the token section instead of claiming none are available.
func attachCredits(ctx context.Context, impl provider.Provider, usage *provider.UsageStatus) {
	reporter, ok := impl.(provider.CreditReporter)
	if !ok {
		return
	}
	if credits, err := reporter.FetchCredits(ctx); err == nil {
		usage.Credits = credits
	}
}

// asConfigError classifies a startup failure as CONFIG_ERROR. The resolver and
// filesystem report plain errors, which StatusFrom would otherwise label
// INTERNAL: an unreadable credential file is a configuration problem, not a bug.
func asConfigError(err error) error {
	if status := provider.StatusFrom(err); status.Code != provider.StatusInternal {
		return status
	}
	return &provider.Status{Code: provider.StatusConfigError, Details: err.Error()}
}

// emitFailure reports a configuration failure once, in the selected format. The
// human report writes nothing to stdout on failure, which Emit decides.
func emitFailure(stdout, stderr io.Writer, name string, display formatter.DisplayOptions, err error) error {
	return formatter.Emit(stdout, stderr, name, nil, provider.StatusFrom(err), display)
}

// newCredentialSet registers the supported auth:// schemes. Env names are never
// configurable, so there is deliberately no env scheme here.
func newCredentialSet() (*resolver.Set, error) {
	set := resolver.NewSet()

	fileResolver, err := file.New(file.Options{})
	if err != nil {
		return nil, err
	}
	if err := set.Register(file.Scheme, fileResolver); err != nil {
		return nil, err
	}
	if err := set.Register(text.Scheme, text.New()); err != nil {
		return nil, err
	}
	return set, nil
}

// resolveCredential follows one order for every provider: the configured
// providers.<name>.auth reference, then the provider's conventional environment
// variable, then a clear error listing both.
func resolveCredential(ctx context.Context, cfg *config.Config, spec provider.Spec, creds *resolver.Set) (secret.Secret, error) {
	if auth := cfg.AuthFor(spec.Name); auth != "" {
		credential, err := creds.ResolveString(ctx, auth)
		if err != nil {
			return "", fmt.Errorf("providers.%s.auth: %w", spec.Name, err)
		}
		return credential, nil
	}

	if spec.EnvKey != "" {
		if value := strings.TrimSpace(os.Getenv(spec.EnvKey)); value != "" {
			return secret.Secret(value), nil
		}

		// The upstream CLI's own file is a convenience, not a requirement: it is
		// used when it exists and skipped silently when it does not.
		if spec.DefaultPath != nil {
			if path := spec.DefaultPath(); path != "" {
				if _, statErr := os.Stat(path); statErr == nil {
					credential, err := creds.ResolveString(ctx, file.Scheme+"://"+path)
					if err != nil {
						return "", fmt.Errorf("providers.%s.auth (default location %s): %w", spec.Name, path, err)
					}
					return credential, nil
				}
			}
		}

		details := fmt.Sprintf("no credentials: set providers.%s.auth or $%s", spec.Name, spec.EnvKey)
		if path := defaultPath(spec); path != "" {
			details += fmt.Sprintf(", or create %s", path)
		}
		if spec.CredentialDesc != "" {
			details += " (needs " + spec.CredentialDesc + ")"
		}
		return "", &provider.Status{Code: provider.StatusConfigError, Details: details}
	}

	// The provider needs no credential at all.
	return "", nil
}

// defaultPath reports the provider's conventional credential file, if any.
func defaultPath(spec provider.Spec) string {
	if spec.DefaultPath == nil {
		return ""
	}
	return spec.DefaultPath()
}
