package opencodego

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"agent-usage-check/internal/provider"
	"agent-usage-check/internal/secret"
)

const (
	// DefaultEndpoint is the canonical endpoint for OpenCode Go usage.
	DefaultEndpoint = "https://opencode.ai/inference/go/v1/usage"
)

// Spec declares this provider's fixed identity.
var Spec = provider.Spec{
	Name:           "opencode-go",
	EnvKey:         "OPENCODE_API_KEY",
	CredentialDesc: "OpenCode Zen / Go API key",
}

// usageWindow is one quota window as reported by the usage endpoint.
// percent is the *used* percentage, resetsAt is an RFC3339 timestamp.
type usageWindow struct {
	Status   string   `json:"status"`
	Percent  *float64 `json:"percent"`
	ResetsAt string   `json:"resetsAt"`
}

type usageResponse struct {
	Usage struct {
		Rolling *usageWindow `json:"rolling"`
		Weekly  *usageWindow `json:"weekly"`
		Monthly *usageWindow `json:"monthly"`
	} `json:"usage"`
}

// Provider reads the OpenCode Go usage endpoint.
type Provider struct {
	token      secret.Secret
	endpoint   string
	httpClient *http.Client
}

// Options configures a provider. The caller resolves the credential first.
type Options struct {
	Endpoint string
	Token    secret.Secret
	HTTP     *http.Client
}

// New validates its inputs so a half-built provider fails here rather than on
// the first fetch.
func New(opts Options) (*Provider, error) {
	if opts.Endpoint == "" {
		opts.Endpoint = DefaultEndpoint
	}
	if !strings.HasPrefix(opts.Endpoint, "https://") && !strings.HasPrefix(opts.Endpoint, "http://") {
		return nil, fmt.Errorf("opencode-go: endpoint must be an http(s) URL, got %q", opts.Endpoint)
	}
	if opts.Token.IsEmpty() {
		return nil, errors.New("opencode-go: token is required")
	}
	client := opts.HTTP
	if client == nil {
		client = provider.NewHTTPClient()
	}
	return &Provider{
		token:      opts.Token,
		endpoint:   opts.Endpoint,
		httpClient: client,
	}, nil
}

// Name implements provider.Provider.
func (p *Provider) Name() string { return "opencode-go" }

// ParseToken extracts the API key from an opencode auth.json document, checking
// the opencode-go entry before the legacy opencode one. The credential may also
// be a bare key, which provider.TokenOrJSON handles.
func ParseToken(raw []byte) (string, error) {
	var entries map[string]any
	if err := json.Unmarshal(raw, &entries); err != nil {
		return "", err
	}
	for _, name := range []string{"opencode-go", "opencode"} {
		entry, ok := entries[name]
		if !ok {
			continue
		}
		if value, ok := entry.(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value), nil
		}
		object, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		for _, field := range []string{"key", "apiKey", "api_key", "token", "access_token"} {
			if value, ok := object[field].(string); ok && strings.TrimSpace(value) != "" {
				return strings.TrimSpace(value), nil
			}
		}
	}
	return "", errors.New("no opencode-go/opencode key in the credential document")
}

func clampPercent(v float64) int {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	used := int(math.Round(v))
	if used < 0 {
		return 0
	}
	if used > 100 {
		return 100
	}
	return used
}

func convertWindow(w *usageWindow, now time.Time) *provider.Window {
	if w == nil {
		return nil
	}
	res := &provider.Window{}
	if w.Percent != nil {
		used := clampPercent(*w.Percent)
		rem := 100 - used
		res.UsedPercent = &used
		res.RemainingPercent = &rem
	}
	if w.ResetsAt != "" {
		var t time.Time
		var err error
		if t, err = time.Parse(time.RFC3339Nano, w.ResetsAt); err != nil {
			t, err = time.Parse(time.RFC3339, w.ResetsAt)
		}
		if err == nil {
			res.ResetTime = &t
			dur := t.Sub(now)
			if dur < 0 {
				dur = 0
			}
			res.ResetAfter = &dur
		}
	}
	return res
}

func (p *Provider) FetchUsage(ctx context.Context) (*provider.UsageStatus, error) {
	key := p.token.Raw()
	endpoint := p.endpoint
	if endpoint == "" {
		endpoint = DefaultEndpoint
	}
	client := p.httpClient
	if client == nil {
		client = provider.NewHTTPClient()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("User-Agent", "agent-usage-check")

	resp, err := client.Do(req)
	if err != nil {
		return nil, provider.NetworkError(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, provider.StatusError(resp)
	}

	var usage usageResponse
	if err := json.NewDecoder(resp.Body).Decode(&usage); err != nil {
		return nil, &provider.Status{Code: provider.StatusParseFailed, Details: "response is not the expected JSON"}
	}

	now := time.Now()
	rolling := convertWindow(usage.Usage.Rolling, now)
	weekly := convertWindow(usage.Usage.Weekly, now)
	monthly := convertWindow(usage.Usage.Monthly, now)
	if monthly != nil {
		// The monthly window follows the billing date, so its reset is meaningful
		// even when nothing has been used.
		monthly.Calendar = true
	}

	if rolling == nil && weekly == nil && monthly == nil {
		return nil, fmt.Errorf("no usage windows found in opencode-go response")
	}

	windows := map[string]*provider.Window{}
	if rolling != nil {
		windows["5h"] = rolling
		windows["rolling"] = rolling
	}
	if weekly != nil {
		windows["1w"] = weekly
		windows["weekly"] = weekly
	}
	if monthly != nil {
		windows["monthly"] = monthly
		windows["1m"] = monthly
	}

	group := provider.Group{
		Name:      "OpenCode Go",
		Windows:   windows,
		Primary:   rolling,
		Secondary: weekly,
	}

	return &provider.UsageStatus{
		Provider:  p.Name(),
		Groups:    []provider.Group{group},
		Primary:   rolling,
		Secondary: weekly,
		Credits:   nil, // Go is a fixed subscription, no reload tokens
	}, nil
}
