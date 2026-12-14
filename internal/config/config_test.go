package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-usage-check/internal/resolver"
	"agent-usage-check/internal/resolver/file"
	"agent-usage-check/internal/resolver/text"
)

var known = []string{"openai", "agy", "opencode-go"}

func testCreds(t *testing.T) *resolver.Set {
	t.Helper()
	set := resolver.NewSet()
	fileResolver, err := file.New(file.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := set.Register(file.Scheme, fileResolver); err != nil {
		t.Fatal(err)
	}
	if err := set.Register(text.Scheme, text.New()); err != nil {
		t.Fatal(err)
	}
	return set
}

func boolPtr(v bool) *bool { return &v }

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDefault(t *testing.T) {
	cfg := Default()
	if cfg.Format != FormatHuman {
		t.Errorf("Format = %q, want the human report by default", cfg.Format)
	}
	if cfg.Display.Mode != ModeRemaining {
		t.Errorf("Mode = %q, want remaining", cfg.Display.Mode)
	}
	if cfg.Display.Chars.Remaining == "" || cfg.Display.Chars.Used == "" {
		t.Error("default chars are empty")
	}
	if cfg.Display.Format != DefaultDisplayFormat || cfg.Display.Time != DefaultTimeLayout {
		t.Errorf("display defaults = %q / %q", cfg.Display.Format, cfg.Display.Time)
	}
	if cfg.Providers.OpenAI != nil || cfg.Providers.Agy != nil || cfg.Providers.OpenCodeGo != nil {
		t.Error("defaults must not invent provider blocks")
	}
}

func TestLoadOverlaysDefaults(t *testing.T) {
	path := writeConfig(t, `
default_provider: agy
format: text
display:
  mode: used
  chars:
    remaining: "#"
    used: "-"
  format: "%s %s %s"
  time: "15:04"
providers:
  agy:
    enabled: true
    icon: "i"
    exec: /usr/bin/agy
    group: Claude
`)

	cfg := Default()
	if err := Load(path, &cfg); err != nil {
		t.Fatal(err)
	}

	if cfg.DefaultProvider != "agy" || cfg.Format != FormatText || cfg.Display.Mode != ModeUsed {
		t.Errorf("scalars not loaded: %+v", cfg)
	}
	if cfg.Display.Chars.Remaining != "#" || cfg.Display.Chars.Used != "-" {
		t.Errorf("chars not loaded: %+v", cfg.Display.Chars)
	}
	if cfg.Providers.Agy == nil || !cfg.Providers.Agy.IsEnabled() || cfg.Providers.Agy.Exec != "/usr/bin/agy" {
		t.Fatalf("agy block not loaded: %+v", cfg.Providers.Agy)
	}
	if got := cfg.IconFor("agy"); got != "i" {
		t.Errorf("IconFor(agy) = %q", got)
	}
}

func TestLoadKeepsDefaultsForOmittedKeys(t *testing.T) {
	path := writeConfig(t, "providers:\n  agy:\n    enabled: true\n")

	cfg := Default()
	if err := Load(path, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Format != FormatHuman || cfg.Display.Mode != ModeRemaining {
		t.Errorf("omitted keys lost their defaults: %+v", cfg)
	}
	if cfg.Display.Chars.Remaining != DefaultRemainingChar {
		t.Errorf("chars default lost: %q", cfg.Display.Chars.Remaining)
	}
}

func TestLoadRejectsUnknownKeys(t *testing.T) {
	for _, body := range []string{
		"dispay:\n  mode: remaining\n",               // typo in a block name
		"display:\n  mode: remaining\n  x: 1\n",      // unknown nested key
		"providers:\n  openai:\n    auth_path: /x\n", // old schema key
	} {
		cfg := Default()
		if err := Load(writeConfig(t, body), &cfg); err == nil {
			t.Errorf("unknown key accepted:\n%s", body)
		}
	}
}

func TestLoadMissingFileReportsNotExist(t *testing.T) {
	cfg := Default()
	err := Load(filepath.Join(t.TempDir(), "absent.yaml"), &cfg)
	if !os.IsNotExist(err) {
		t.Fatalf("Load() = %v, want a not-exist error", err)
	}
	if cfg.Format != FormatHuman {
		t.Error("a missing file must leave the config untouched")
	}
}

func TestLoadEmptyFileIsNotAnError(t *testing.T) {
	cfg := Default()
	if err := Load(writeConfig(t, ""), &cfg); err != nil {
		t.Fatalf("empty file = %v", err)
	}
}

func TestValidateFormat(t *testing.T) {
	creds := testCreds(t)
	for _, format := range []string{FormatJSON, FormatSimple, FormatText, FormatHuman} {
		cfg := validConfig()
		cfg.Format = format
		if err := cfg.Validate(known, creds); err != nil {
			t.Errorf("format %q rejected: %v", format, err)
		}
	}

	cfg := validConfig()
	cfg.Format = "yaml"
	if err := cfg.Validate(known, creds); err == nil || !strings.Contains(err.Error(), "format:") {
		t.Errorf("invalid format = %v", err)
	}
}

func TestValidateDisplay(t *testing.T) {
	creds := testCreds(t)

	cases := []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{"bad mode", func(c *Config) { c.Display.Mode = "both" }, "display.mode"},
		{"empty remaining char", func(c *Config) { c.Display.Chars.Remaining = "" }, "display.chars.remaining"},
		{"empty used char", func(c *Config) { c.Display.Chars.Used = "" }, "display.chars.used"},
		{"empty time layout", func(c *Config) { c.Display.Time = "  " }, "display.time"},
		{"too few verbs", func(c *Config) { c.Display.Format = "%s %s" }, "display.format"},
		{"too many verbs", func(c *Config) { c.Display.Format = "%s %s %s %s" }, "display.format"},
		{"wrong verb type", func(c *Config) { c.Display.Format = "%d %s %s" }, "display.format"},
		{"unknown verb", func(c *Config) { c.Display.Format = "%z %s %s" }, "display.format"},
		{"no verbs", func(c *Config) { c.Display.Format = "static" }, "display.format"},
	}

	for _, tc := range cases {
		cfg := validConfig()
		tc.mutate(&cfg)
		err := cfg.Validate(known, creds)
		if err == nil {
			t.Errorf("%s accepted", tc.name)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s error = %v, want it to mention %q", tc.name, err, tc.want)
		}
	}
}

func TestResolveDefaultProvider(t *testing.T) {
	creds := testCreds(t)

	cfg := validConfig()
	cfg.DefaultProvider = ""
	cfg.Providers = Providers{}
	if err := cfg.Validate(known, creds); err == nil || !strings.Contains(err.Error(), "no provider is enabled") {
		t.Errorf("zero enabled = %v", err)
	}

	cfg = validConfig()
	cfg.DefaultProvider = ""
	cfg.Providers = Providers{OpenAI: &OpenAI{}, Agy: &Agy{}}
	if err := cfg.Validate(known, creds); err == nil || !strings.Contains(err.Error(), "several providers") {
		t.Errorf("two enabled = %v", err)
	}

	cfg = validConfig()
	cfg.DefaultProvider = ""
	cfg.Providers = Providers{Agy: &Agy{}}
	if err := cfg.Validate(known, creds); err != nil {
		t.Fatalf("single enabled = %v", err)
	}
	if cfg.DefaultProvider != "agy" {
		t.Errorf("derived default_provider = %q, want agy", cfg.DefaultProvider)
	}

	cfg = validConfig()
	cfg.DefaultProvider = "openai"
	cfg.Providers = Providers{OpenAI: &OpenAI{}, Agy: &Agy{Provider: Provider{Enabled: boolPtr(false)}}}
	if err := cfg.Validate(known, creds); err != nil {
		t.Fatalf("explicitly disabled block = %v", err)
	}

	cfg = validConfig()
	cfg.DefaultProvider = "agy"
	cfg.Providers = Providers{OpenAI: &OpenAI{}, Agy: &Agy{Provider: Provider{Enabled: boolPtr(false)}}}
	if err := cfg.Validate(known, creds); err == nil || !strings.Contains(err.Error(), "not enabled") {
		t.Errorf("disabled default = %v", err)
	}

	cfg = validConfig()
	cfg.DefaultProvider = "copilot"
	if err := cfg.Validate(known, creds); err == nil || !strings.Contains(err.Error(), "not a known provider") {
		t.Errorf("unknown default = %v", err)
	}
}

func TestValidateAuth(t *testing.T) {
	creds := testCreds(t)

	valid := []string{
		"text://sk-live-abc",
		"file:///etc/x",
		"text://a/b==c",
	}
	for _, auth := range valid {
		cfg := validConfig()
		cfg.Providers.OpenAI = &OpenAI{Auth: auth}
		cfg.DefaultProvider = "openai"
		if err := cfg.Validate(known, creds); err != nil {
			t.Errorf("auth %q rejected: %v", auth, err)
		}
	}

	invalid := []string{
		"sk-live-abc",            // no scheme
		"env://OPENCODE_API_KEY", // scheme removed on purpose
		"file://relative/x",      // not absolute
		"file:///etc/../shadow",  // traversal
		"text://",                // empty payload
		"text://  padded",        // leading whitespace
	}
	for _, auth := range invalid {
		cfg := validConfig()
		cfg.Providers.OpenAI = &OpenAI{Auth: auth}
		cfg.DefaultProvider = "openai"
		if err := cfg.Validate(known, creds); err == nil || !strings.Contains(err.Error(), "providers.openai.auth") {
			t.Errorf("auth %q = %v, want providers.openai.auth error", auth, err)
		}
	}
}

func TestValidateExecAndEndpoint(t *testing.T) {
	creds := testCreds(t)

	cfg := validConfig()
	cfg.Providers.Agy = &Agy{Exec: "../agy"}
	cfg.DefaultProvider = "agy"
	if err := cfg.Validate(known, creds); err == nil || !strings.Contains(err.Error(), "providers.agy.exec") {
		t.Errorf("relative exec = %v", err)
	}

	cfg = validConfig()
	cfg.Providers.Agy = &Agy{}
	cfg.DefaultProvider = "agy"
	if err := cfg.Validate(known, creds); err != nil {
		t.Errorf("empty exec must fall back to the built-in default: %v", err)
	}

	endpoints := map[string]bool{
		"https://opencode.ai/inference/go/v1/usage": true,
		"http://localhost:8080/usage":               true,
		"http://127.0.0.1:8080/usage":               true,
		"http://[::1]:8080/usage":                   true,
		"http://api.example.com/usage":              false,
		"ftp://api.example.com/usage":               false,
		"https://user:pass@api.example.com/usage":   false,
		"not a url": false,
	}
	for endpoint, wantOK := range endpoints {
		cfg := validConfig()
		cfg.Providers.OpenCodeGo = &OpenCodeGo{Endpoint: endpoint}
		cfg.DefaultProvider = "opencode-go"
		err := cfg.Validate(known, creds)
		if wantOK && err != nil {
			t.Errorf("endpoint %q rejected: %v", endpoint, err)
		}
		if !wantOK && (err == nil || !strings.Contains(err.Error(), "providers.opencode-go.endpoint")) {
			t.Errorf("endpoint %q = %v, want an endpoint error", endpoint, err)
		}
	}
}

func TestApplyFlags(t *testing.T) {
	cfg := validConfig()
	cfg.ApplyFlags("", "")
	if cfg.DefaultProvider != "opencode-go" || cfg.Format != FormatJSON {
		t.Error("empty flags must not override")
	}

	cfg.ApplyFlags("agy", FormatText)
	if cfg.DefaultProvider != "agy" || cfg.Format != FormatText {
		t.Errorf("flags not applied: %+v", cfg)
	}
}

func TestEnabledProvidersAndLookups(t *testing.T) {
	cfg := validConfig()
	cfg.Providers = Providers{
		OpenAI:     &OpenAI{Provider: Provider{Icon: "oa"}},
		Agy:        &Agy{Provider: Provider{Enabled: boolPtr(false), Icon: "ag"}},
		OpenCodeGo: &OpenCodeGo{Provider: Provider{Icon: "oc"}, Auth: "text://k"},
	}

	got := cfg.EnabledProviders()
	if strings.Join(got, ",") != "openai,opencode-go" {
		t.Errorf("EnabledProviders() = %v", got)
	}
	if cfg.IconFor("agy") != "ag" {
		t.Errorf("IconFor(agy) = %q, want the icon even when disabled", cfg.IconFor("agy"))
	}
	if cfg.IconFor("nope") != "" {
		t.Error("IconFor(unknown) must be empty")
	}
	if cfg.AuthFor("opencode-go") != "text://k" {
		t.Errorf("AuthFor(opencode-go) = %q", cfg.AuthFor("opencode-go"))
	}
	if cfg.AuthFor("agy") != "" {
		t.Error("AuthFor(agy) must be empty")
	}
}

// validConfig satisfies every validation rule.
func validConfig() Config {
	return Config{
		DefaultProvider: "opencode-go",
		Format:          FormatJSON,
		Display: Display{
			Mode:   ModeRemaining,
			Reset:  ResetRelative,
			Chars:  Chars{Remaining: DefaultRemainingChar, Used: DefaultUsedChar},
			Format: DefaultDisplayFormat,
			Time:   DefaultTimeLayout,
		},
		Providers: Providers{
			OpenCodeGo: &OpenCodeGo{Auth: "text://key"},
		},
	}
}

// TestLoadRejectsSecondDocument is the R8 regression: KnownFields only guards
// the first decode, so an appended document (with unknown keys, or malformed)
// would otherwise be ignored without a diagnostic.
func TestLoadRejectsSecondDocument(t *testing.T) {
	cases := map[string]string{
		"second document with unknown key": "format: json\n---\ndispay: nope\n",
		"malformed second document":        "format: json\n---\n{broken\n",
		"valid second document":            "format: json\n---\nformat: text\n",
		"trailing scalar":                  "format: json\n---\njust a string\n",
	}

	for name, body := range cases {
		cfg := Default()
		if err := Load(writeConfig(t, body), &cfg); err == nil {
			t.Errorf("%s: accepted trailing YAML content", name)
		}
	}
}

// TestDisplayFormatGrammar is the R7 regression. Checking rendered output for a
// "%!" marker cannot see argument indexes, which consume arguments without a
// diagnostic, and it rejects a legitimate literal "%%!".
func TestDisplayFormatGrammar(t *testing.T) {
	accepted := []string{
		"%2s  5hr: %s 1w: %s",
		"%s %s %s",
		"%s %s %s literal %%!",
		"%s%% %s %s",
		"%.0s%s%s",
		"%-2s %4s %s",
	}
	for _, format := range accepted {
		if err := validateDisplayFormat(format); err != nil {
			t.Errorf("validateDisplayFormat(%q) = %v, want nil", format, err)
		}
	}

	rejected := []string{
		"",
		"%s %s",
		"%s %s %s %s",
		"static",
		"%d %s %s",
		"%z %s %s",
		"%[3]s",
		"%[3]s %[1]s %[2]s %[3]s",
		"%v %q %x",
		"%s %% %s",
		"%s %s %",
		"%*s %s %s",
	}
	for _, format := range rejected {
		if err := validateDisplayFormat(format); err == nil {
			t.Errorf("validateDisplayFormat(%q) = nil, want an error", format)
		}
	}
}

// TestDisplayFormatRejectsMalformedPrecision is the round-2 R7 regression: the
// grammar must accept at most one precision, otherwise fmt diagnostics reach the
// rendered status bar.
func TestDisplayFormatRejectsMalformedPrecision(t *testing.T) {
	for _, format := range []string{
		"%..s %s %s",
		"%1.2.3s %s %s",
		"%.2.s %s %s",
	} {
		if err := validateDisplayFormat(format); err == nil {
			t.Errorf("validateDisplayFormat(%q) = nil, want an error", format)
		}
	}

	// Legitimate width/precision combinations must still be accepted.
	for _, format := range []string{
		"%+-#08.3s %s %s",
		"%.s %s %s",
		"%2s %s %s",
		"%-4.1s%s%s",
		"%.s.s %s %s", // "%.s" verb followed by the literal ".s"
	} {
		if err := validateDisplayFormat(format); err != nil {
			t.Errorf("validateDisplayFormat(%q) = %v, want nil", format, err)
		}
	}
}

// TestValidateAgyTimeout covers providers.agy.timeout: agy may take minutes, so the
// value must be a positive duration and is otherwise rejected at startup.
func TestValidateAgyTimeout(t *testing.T) {
	creds := testCreds(t)

	for _, timeout := range []string{"2m", "90s", "1h30m"} {
		cfg := validConfig()
		cfg.Providers.Agy = &Agy{Timeout: timeout}
		cfg.DefaultProvider = "opencode-go"
		if err := cfg.Validate(known, creds); err != nil {
			t.Errorf("timeout %q rejected: %v", timeout, err)
		}
		if got := cfg.Providers.Agy.TimeoutDuration(); got <= 0 {
			t.Errorf("TimeoutDuration() = %s for %q", got, timeout)
		}
	}

	for _, timeout := range []string{"2", "abc", "0s", "-5s"} {
		cfg := validConfig()
		cfg.Providers.Agy = &Agy{Timeout: timeout}
		cfg.DefaultProvider = "opencode-go"
		if err := cfg.Validate(known, creds); err == nil {
			t.Errorf("timeout %q accepted", timeout)
		}
	}

	// Unset means the provider default.
	cfg := validConfig()
	cfg.Providers.Agy = &Agy{}
	if got := cfg.Providers.Agy.TimeoutDuration(); got != 0 {
		t.Errorf("unset timeout = %s, want 0 so the provider default applies", got)
	}
}

// TestLoadAgyArgs covers the knob that keeps an older agy working: the JSON body
// is the same across releases, only the command line differs.
func TestLoadAgyArgs(t *testing.T) {
	path := writeConfig(t, `providers:
  agy:
    enabled: true
    exec: /usr/bin/agy
    args: ["-p", "/usage", "-output-format", "json"]
`)
	cfg := Default()
	if err := Load(path, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Providers.Agy == nil {
		t.Fatal("agy block was dropped")
	}
	want := []string{"-p", "/usage", "-output-format", "json"}
	if strings.Join(cfg.Providers.Agy.Args, " ") != strings.Join(want, " ") {
		t.Errorf("args = %q, want %q", cfg.Providers.Agy.Args, want)
	}
}

func TestValidateAgyArgsEmpty(t *testing.T) {
	creds := testCreds(t)

	cfg := validConfig()
	cfg.Providers.Agy = &Agy{Args: []string{"usage", ""}}
	cfg.DefaultProvider = "agy"
	err := cfg.Validate(known, creds)
	if err == nil || !strings.Contains(err.Error(), "providers.agy.args[1]") {
		t.Errorf("empty argument = %v, want providers.agy.args[1]", err)
	}
}
