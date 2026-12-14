// Package config loads, defaults and validates the YAML configuration. It is
// the only package that knows the on-disk schema.
package config

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"agent-usage-check/internal/pathx"
	"agent-usage-check/internal/resolver"
)

// Output formats accepted by format.
const (
	FormatJSON   = "json"
	FormatSimple = "simple"
	FormatText   = "text"
	FormatHuman  = "human"
)

// Display modes accepted by display.mode.
const (
	ModeRemaining = "remaining"
	ModeUsed      = "used"
)

// Reset representations accepted by display.reset.
const (
	// ResetRelative says how long is left, for example "4h53m".
	ResetRelative = "relative"
	// ResetAbsolute says when the window resets, in UTC.
	ResetAbsolute = "absolute"
)

// Defaults applied when the configuration file leaves a key out.
const (
	DefaultDisplayFormat = "%2s  5hr: %s 1w: %s"
	DefaultTimeLayout    = "2006-01-02 15:04"
	DefaultRemainingChar = "■"
	DefaultUsedChar      = "□"
)

// Config is the whole configuration file.
type Config struct {
	DefaultProvider string    `yaml:"default_provider"`
	Format          string    `yaml:"format"`
	Display         Display   `yaml:"display"`
	Providers       Providers `yaml:"providers"`
}

// Display controls rendering for the simple, text and human formats. It does
// not change the JSON payload's shape beyond selecting usage or remaining.
type Display struct {
	Mode   string `yaml:"mode"`
	Reset  string `yaml:"reset"`
	Chars  Chars  `yaml:"chars"`
	Format string `yaml:"format"`
	Time   string `yaml:"time"`
}

// Chars holds the progress bar glyphs.
type Chars struct {
	Remaining string `yaml:"remaining"`
	Used      string `yaml:"used"`
}

// Providers holds one optional block per provider.
type Providers struct {
	OpenAI     *OpenAI     `yaml:"openai"`
	Agy        *Agy        `yaml:"agy"`
	OpenCodeGo *OpenCodeGo `yaml:"opencode-go"`
}

// Provider is the part of a provider block shared by all providers.
type Provider struct {
	// Enabled is nil when the key is absent, which means "the block exists, so
	// use it". An explicit false keeps the block for reference but disables it.
	Enabled *bool  `yaml:"enabled"`
	Icon    string `yaml:"icon"`
}

// IsEnabled reports whether the provider should be selectable.
func (p Provider) IsEnabled() bool { return p.Enabled == nil || *p.Enabled }

// OpenAI reads a ChatGPT/Codex usage endpoint.
type OpenAI struct {
	Provider `yaml:",inline"`
	Auth     string `yaml:"auth"`
}

// Agy shells out to the Antigravity binary.
type Agy struct {
	Provider `yaml:",inline"`
	Exec     string `yaml:"exec"`
	// Args is the command line handed to Exec. agy changed it between releases,
	// so it is configured rather than detected.
	Args  []string `yaml:"args"`
	Group string   `yaml:"group"`
	// Timeout bounds one run, as a Go duration. Empty selects the provider's
	// default, which is deliberately generous: agy verifies on its own side.
	Timeout string `yaml:"timeout"`
}

// TimeoutDuration parses the configured timeout. A zero result means "use the
// provider default"; Validate has already rejected anything unparsable.
func (a *Agy) TimeoutDuration() time.Duration {
	if a == nil || a.Timeout == "" {
		return 0
	}
	parsed, err := time.ParseDuration(a.Timeout)
	if err != nil || parsed <= 0 {
		return 0
	}
	return parsed
}

// OpenCodeGo reads the OpenCode Go usage endpoint.
type OpenCodeGo struct {
	Provider `yaml:",inline"`
	Auth     string `yaml:"auth"`
	Endpoint string `yaml:"endpoint"`
}

// Default returns the configuration used when no file is present.
func Default() Config {
	return Config{
		// The default is the human report: a bare invocation should explain itself.
		// A status bar or a script names its format explicitly.
		Format: FormatHuman,
		Display: Display{
			Mode:   ModeRemaining,
			Reset:  ResetRelative,
			Chars:  Chars{Remaining: DefaultRemainingChar, Used: DefaultUsedChar},
			Format: DefaultDisplayFormat,
			Time:   DefaultTimeLayout,
		},
	}
}

// Load reads path over cfg. A missing file leaves cfg untouched and returns an
// error matching fs.ErrNotExist, so the caller decides whether that is fatal.
func Load(path string, cfg *Config) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()

	decoder := yaml.NewDecoder(file)
	decoder.KnownFields(true)
	if err := decoder.Decode(cfg); err != nil {
		// An empty file decodes to io.EOF, which is not a configuration error.
		if errors.Is(err, io.EOF) {
			return nil
		}
		return fmt.Errorf("%s: %w", path, err)
	}

	// A second document would be silently ignored, including its unknown keys,
	// which defeats the fail-fast promise of KnownFields.
	var extra yaml.Node
	switch err := decoder.Decode(&extra); {
	case err == nil:
		return fmt.Errorf("%s: only one YAML document is supported", path)
	case !errors.Is(err, io.EOF):
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// ApplyFlags overlays the flags that survived the CLI cleanup. It relies on
// every flag defaulting to its zero value: a non-empty value means the user
// passed it.
func (c *Config) ApplyFlags(provider, format string) {
	if provider != "" {
		c.DefaultProvider = provider
	}
	if format != "" {
		c.Format = format
	}
}

// Validate checks every field and derives default_provider when it is unset.
// known lists the canonical provider names.
func (c *Config) Validate(known []string, creds *resolver.Set) error {
	var errs []error
	add := func(err error) {
		if err != nil {
			errs = append(errs, err)
		}
	}

	add(c.validateFormat())
	add(c.validateDisplay())
	add(c.validateProviders(creds))
	add(c.resolveDefaultProvider(known))

	return errors.Join(errs...)
}

func (c *Config) validateFormat() error {
	switch c.Format {
	case FormatJSON, FormatSimple, FormatText, FormatHuman:
		return nil
	}
	return fmt.Errorf("format: must be %s, %s, %s or %s, got %q",
		FormatJSON, FormatSimple, FormatText, FormatHuman, c.Format)
}

func (c *Config) validateDisplay() error {
	var errs []error

	if c.Display.Mode != ModeRemaining && c.Display.Mode != ModeUsed {
		errs = append(errs, fmt.Errorf("display.mode: must be %s or %s, got %q", ModeRemaining, ModeUsed, c.Display.Mode))
	}
	if c.Display.Reset != ResetRelative && c.Display.Reset != ResetAbsolute {
		errs = append(errs, fmt.Errorf("display.reset: must be %s or %s, got %q",
			ResetRelative, ResetAbsolute, c.Display.Reset))
	}
	if c.Display.Chars.Remaining == "" {
		errs = append(errs, errors.New("display.chars.remaining: must not be empty"))
	}
	if c.Display.Chars.Used == "" {
		errs = append(errs, errors.New("display.chars.used: must not be empty"))
	}
	if err := validateDisplayFormat(c.Display.Format); err != nil {
		errs = append(errs, err)
	}
	if strings.TrimSpace(c.Display.Time) == "" {
		errs = append(errs, errors.New("display.time: must not be empty"))
	}
	return errors.Join(errs...)
}

// validateDisplayFormat parses the template instead of inspecting rendered
// output. Rendering cannot distinguish a malformed template from a legitimate
// literal "%%!", and argument indexes such as %[3]s consume the arguments
// without producing any diagnostic.
//
// The accepted grammar is deliberately small: %% escapes, optional flags, width
// and precision, and exactly three %s verbs for (icon, 5hr, 1w).
func validateDisplayFormat(format string) error {
	verbs := 0

	for i := 0; i < len(format); i++ {
		if format[i] != '%' {
			continue
		}
		i++
		if i >= len(format) {
			return fmt.Errorf("display.format: trailing %%%% in %q", format)
		}
		if format[i] == '%' {
			continue
		}

		for i < len(format) && strings.ContainsRune("+-# 0", rune(format[i])) {
			i++
		}
		for i < len(format) && isASCIIDigit(format[i]) {
			i++
		}
		// At most one precision, and only after the width. Accepting any run of
		// digits and dots would let "%1.2.3s" through and leak a fmt diagnostic
		// into the rendered status.
		if i < len(format) && format[i] == '.' {
			i++
			for i < len(format) && isASCIIDigit(format[i]) {
				i++
			}
		}
		if i >= len(format) {
			return fmt.Errorf("display.format: incomplete verb in %q", format)
		}
		if format[i] != 's' {
			return fmt.Errorf("display.format: only %%s verbs are supported, found %%%c in %q", format[i], format)
		}
		verbs++
	}

	if verbs != 3 {
		return fmt.Errorf("display.format: want exactly 3 %%s verbs (icon, 5hr, 1w), found %d in %q", verbs, format)
	}
	return nil
}

func (c *Config) validateProviders(creds *resolver.Set) error {
	var errs []error

	for _, block := range c.Providers.blocks() {
		if block.Auth != "" {
			if err := validateAuth(block.Name, block.Auth, creds); err != nil {
				errs = append(errs, err)
			}
		}
		if block.Exec != "" {
			if err := pathx.ValidateExec(block.Exec); err != nil {
				errs = append(errs, fmt.Errorf("providers.%s.exec: %w", block.Name, err))
			}
		}
		for i, arg := range block.Args {
			if arg == "" {
				errs = append(errs, fmt.Errorf("providers.%s.args[%d]: must not be empty", block.Name, i))
			}
		}
		if block.Timeout != "" {
			if err := validateDuration("providers."+block.Name+".timeout", block.Timeout); err != nil {
				errs = append(errs, err)
			}
		}
		if block.Endpoint != "" {
			if err := validateEndpoint(block.Name, block.Endpoint); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// validateDuration rejects anything time.ParseDuration accepts but we do not: a
// non-positive value would make every run time out immediately.
func validateDuration(key, raw string) error {
	parsed, err := time.ParseDuration(raw)
	if err != nil {
		// Naming the shape matters: from Nix an int such as 300 arrives as "300".
		return fmt.Errorf("%s: %w (want a duration with a unit, such as \"2m\")", key, err)
	}
	if parsed <= 0 {
		return fmt.Errorf("%s: must be greater than zero, got %q", key, raw)
	}
	return nil
}

func validateAuth(name, raw string, creds *resolver.Set) error {
	ref, err := resolver.ParseRef(raw)
	if err != nil {
		return fmt.Errorf("providers.%s.auth: %w", name, err)
	}
	if err := creds.Validate(ref); err != nil {
		return fmt.Errorf("providers.%s.auth: %w", name, err)
	}
	return nil
}

// validateEndpoint keeps the credential off cleartext transport. Plain HTTP is
// accepted only for loopback hosts, which never leave the machine.
func validateEndpoint(name, raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("providers.%s.endpoint: %w", name, err)
	}
	if parsed.Hostname() == "" {
		return fmt.Errorf("providers.%s.endpoint: missing host in %q", name, raw)
	}
	if parsed.User != nil {
		return fmt.Errorf("providers.%s.endpoint: must not embed credentials", name)
	}
	switch parsed.Scheme {
	case "https":
		return nil
	case "http":
		if isLoopback(parsed.Hostname()) {
			return nil
		}
		return fmt.Errorf("providers.%s.endpoint: http is allowed only for loopback hosts, got %q", name, raw)
	}
	return fmt.Errorf("providers.%s.endpoint: must use https, got %q", name, raw)
}

func isASCIIDigit(b byte) bool { return b >= '0' && b <= '9' }

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// resolveDefaultProvider derives default_provider from the enabled blocks when
// the key is absent, and validates it when it is present.
func (c *Config) resolveDefaultProvider(known []string) error {
	enabled := c.EnabledProviders()

	if c.DefaultProvider != "" {
		if !contains(known, c.DefaultProvider) {
			return fmt.Errorf("default_provider: %q is not a known provider (want %s)",
				c.DefaultProvider, strings.Join(known, ", "))
		}
		if !contains(enabled, c.DefaultProvider) {
			return fmt.Errorf("default_provider: %q is not enabled or has no providers.%s block",
				c.DefaultProvider, c.DefaultProvider)
		}
		return nil
	}

	switch len(enabled) {
	case 1:
		c.DefaultProvider = enabled[0]
		return nil
	case 0:
		return errors.New("default_provider: unset and no provider is enabled")
	}
	return fmt.Errorf("default_provider: unset and several providers are enabled (%s); set it explicitly",
		strings.Join(enabled, ", "))
}

// EnabledProviders lists the providers with a block that is not disabled.
func (c *Config) EnabledProviders() []string {
	var names []string
	for _, block := range c.Providers.blocks() {
		if block.Enabled {
			names = append(names, block.Name)
		}
	}
	return names
}

// IconFor returns the configured glyph for name, or an empty string.
func (c *Config) IconFor(name string) string {
	for _, block := range c.Providers.blocks() {
		if block.Name == name {
			return block.Icon
		}
	}
	return ""
}

// AuthFor returns the configured auth reference for name, or an empty string.
func (c *Config) AuthFor(name string) string {
	for _, block := range c.Providers.blocks() {
		if block.Name == name {
			return block.Auth
		}
	}
	return ""
}

// blockInfo flattens the per-provider fields that validation and selection need.
type blockInfo struct {
	Name     string
	Enabled  bool
	Icon     string
	Auth     string
	Endpoint string
	Exec     string
	Args     []string
	Timeout  string
}

func (p Providers) blocks() []blockInfo {
	blocks := make([]blockInfo, 0, 3)
	if p.OpenAI != nil {
		blocks = append(blocks, blockInfo{
			Name: "openai", Enabled: p.OpenAI.IsEnabled(), Icon: p.OpenAI.Icon, Auth: p.OpenAI.Auth,
		})
	}
	if p.Agy != nil {
		blocks = append(blocks, blockInfo{
			Name: "agy", Enabled: p.Agy.IsEnabled(), Icon: p.Agy.Icon,
			Exec: p.Agy.Exec, Args: p.Agy.Args, Timeout: p.Agy.Timeout,
		})
	}
	if p.OpenCodeGo != nil {
		blocks = append(blocks, blockInfo{
			Name: "opencode-go", Enabled: p.OpenCodeGo.IsEnabled(), Icon: p.OpenCodeGo.Icon,
			Auth: p.OpenCodeGo.Auth, Endpoint: p.OpenCodeGo.Endpoint,
		})
	}
	return blocks
}

func contains(haystack []string, needle string) bool {
	for _, item := range haystack {
		if item == needle {
			return true
		}
	}
	return false
}
