// Command agent-usage-check reports AI agent rate limits for status bars and
// scripts. Configuration is the primary interface; the flags only select a
// config file, a provider, an output format and the detail report.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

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

// version is overridden at build time via -ldflags "-X main.version=1.0.0".
var version = "dev"

// errUsage marks a usage problem that parseFlags has already printed.
var errUsage = errors.New("usage error")

// options holds the flags that survived the move to a config-first design.
type options struct {
	configPath string
	provider   string
	format     string
	details    bool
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
	fs.StringVar(&opts.format, "format", "", "output format: json, ashell or text")
	fs.BoolVar(&opts.details, "details", false, "print the detailed usage report")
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
		fmt.Println("agent-usage-check", version)
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, opts); err != nil {
		// Fetch failures have already been reported on stderr by the emitter.
		if !errors.Is(err, formatter.ErrReported) {
			fmt.Fprintln(os.Stderr, "agent-usage-check:", err)
		}
		os.Exit(1)
	}
}

func run(ctx context.Context, opts options) error {
	path, err := resolveConfigPath(opts.configPath)
	if err != nil {
		return err
	}

	creds, err := newCredentialSet()
	if err != nil {
		return err
	}

	cfg := config.Default()
	if err := loadConfig(path, &cfg, opts.configPath != ""); err != nil {
		return err
	}
	cfg.ApplyFlags(opts.provider, opts.format)

	client := &http.Client{Timeout: 15 * time.Second}
	if err := cfg.Validate(specNames(client), creds); err != nil {
		return err
	}

	spec, ok := lookupSpec(client, cfg.DefaultProvider)
	if !ok {
		return fmt.Errorf("unknown provider %q", cfg.DefaultProvider)
	}

	credential, err := resolveCredential(ctx, &cfg, spec, creds)
	if err != nil {
		return err
	}

	impl, err := build(client, spec, &cfg, credential)
	if err != nil {
		return err
	}

	usage, fetchErr := impl.FetchUsage(ctx)
	status := provider.StatusFrom(fetchErr)

	display := formatter.DisplayOptions{
		Format:        formatter.Format(cfg.Format),
		Mode:          cfg.Display.Mode,
		Icon:          cfg.IconFor(spec.Name),
		RemainingChar: cfg.Display.Chars.Remaining,
		UsedChar:      cfg.Display.Chars.Used,
		TextFormat:    cfg.Display.Format,
		TimeLayout:    cfg.Display.Time,
	}

	if opts.details {
		if !status.IsOK() {
			fmt.Fprintf(os.Stderr, "agent-usage-check: %s\n", status.Error())
			return formatter.ErrReported
		}
		fmt.Print(formatter.Report(usage, time.Now(), display))
		return nil
	}

	return formatter.Emit(os.Stdout, os.Stderr, spec.Name, usage, status, display)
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
		details := fmt.Sprintf("no credentials: set providers.%s.auth or $%s", spec.Name, spec.EnvKey)
		if spec.CredentialDesc != "" {
			details += " (needs " + spec.CredentialDesc + ")"
		}
		return "", &provider.Status{Code: provider.StatusConfigError, Details: details}
	}

	// The provider needs no credential at all.
	return "", nil
}
