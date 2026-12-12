package openai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agent-usage-check/internal/provider"
	"agent-usage-check/internal/secret"
)

const (
	DefaultCreditsEndpoint = "https://chatgpt.com/backend-api/wham/rate-limit-reset-credits"
	DefaultUsageEndpoint   = "https://chatgpt.com/backend-api/wham/usage"
)

// Spec declares this provider's fixed identity.
var Spec = provider.Spec{
	Name:           "openai",
	EnvKey:         "OPENAI_ACCESS_TOKEN",
	CredentialDesc: "ChatGPT/Codex OAuth access token (tokens.access_token from auth.json), not an sk- API key",
	// The Codex CLI's own credential file. Reading it keeps the token current
	// across the refreshes that CLI performs.
	DefaultPath: func() string {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		return filepath.Join(home, ".codex", "auth.json")
	},
}

type authFile struct {
	Tokens struct {
		AccessToken string `json:"access_token"`
	} `json:"tokens"`
}

type windowResponse struct {
	UsedPercent      *int   `json:"used_percent"`
	RemainingPercent *int   `json:"remaining_percent"`
	ResetAfter       *int64 `json:"reset_after_seconds"`
}

type usageResponse struct {
	RateLimit struct {
		PrimaryWindow   *windowResponse `json:"primary_window"`
		SecondaryWindow *windowResponse `json:"secondary_window"`
	} `json:"rate_limit"`
	PrimaryWindow   *windowResponse `json:"primary_window"`
	SecondaryWindow *windowResponse `json:"secondary_window"`
}

type creditItem struct {
	Status    string `json:"status"`
	ExpiresAt string `json:"expires_at"`
}

type creditsResponse struct {
	AvailableCount        *int         `json:"available_count"`
	Credits               []creditItem `json:"credits"`
	RateLimitResetCredits []creditItem `json:"rate_limit_reset_credits"`
	Items                 []creditItem `json:"items"`
}

// Provider reads the ChatGPT/Codex usage and credits endpoints.
type Provider struct {
	token           secret.Secret
	creditsEndpoint string
	usageEndpoint   string
	client          *http.Client
}

// Options configures a provider. The caller resolves the credential first, so a
// missing or unreadable credential never reaches this constructor.
type Options struct {
	Token secret.Secret
	HTTP  *http.Client
}

// New validates its inputs so a half-built provider fails here rather than on
// the first fetch.
func New(opts Options) (*Provider, error) {
	if opts.Token.IsEmpty() {
		return nil, errors.New("openai: token is required")
	}
	// The usage endpoint is ChatGPT's backend: it accepts a Codex OAuth access
	// token and rejects API keys. Failing here is far clearer than the 401 the
	// endpoint would return, and it saves a request.
	if strings.HasPrefix(opts.Token.Raw(), "sk-") {
		return nil, errors.New(
			"openai: this provider needs the Codex OAuth access token " +
				"(tokens.access_token in ~/.codex/auth.json), not an sk- API key")
	}

	client := opts.HTTP
	if client == nil {
		client = provider.NewHTTPClient()
	}
	return &Provider{
		token:           opts.Token,
		creditsEndpoint: DefaultCreditsEndpoint,
		usageEndpoint:   DefaultUsageEndpoint,
		client:          client,
	}, nil
}

// Name implements provider.Provider.
func (p *Provider) Name() string { return "openai" }

// ParseToken extracts tokens.access_token from a Codex auth.json document. The
// credential may also be a bare token, which provider.TokenOrJSON handles.
func ParseToken(raw []byte) (string, error) {
	var auth authFile
	if err := json.Unmarshal(raw, &auth); err != nil {
		return "", err
	}
	if auth.Tokens.AccessToken == "" {
		return "", errors.New("tokens.access_token is missing")
	}
	return auth.Tokens.AccessToken, nil
}

func getJSON(ctx context.Context, client *http.Client, endpoint, token string, destination any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("User-Agent", "agent-usage-check")

	response, err := client.Do(request)
	if err != nil {
		return provider.NetworkError(err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return provider.StatusError(response)
	}
	if err := json.NewDecoder(response.Body).Decode(destination); err != nil {
		return &provider.Status{Code: provider.StatusParseFailed, Details: "response is not the expected JSON"}
	}
	return nil
}

func creditsFrom(response creditsResponse) []creditItem {
	if len(response.Credits) > 0 {
		return response.Credits
	}
	if len(response.RateLimitResetCredits) > 0 {
		return response.RateLimitResetCredits
	}
	return response.Items
}

func convertWindow(w *windowResponse) *provider.Window {
	if w == nil {
		return nil
	}
	res := &provider.Window{
		UsedPercent:      w.UsedPercent,
		RemainingPercent: w.RemainingPercent,
	}
	if w.ResetAfter != nil {
		dur := time.Duration(*w.ResetAfter) * time.Second
		res.ResetAfter = &dur
		t := time.Now().Add(dur)
		res.ResetTime = &t
	}
	return res
}

func (p *Provider) FetchUsage(ctx context.Context) (*provider.UsageStatus, error) {
	token := p.token.Raw()
	client := p.client
	if client == nil {
		client = provider.NewHTTPClient()
	}

	usageEp := p.usageEndpoint
	if usageEp == "" {
		usageEp = DefaultUsageEndpoint
	}

	var usage usageResponse
	if err := getJSON(ctx, client, usageEp, token, &usage); err != nil {
		return nil, err
	}

	primaryResp := usage.RateLimit.PrimaryWindow
	if primaryResp == nil {
		primaryResp = usage.PrimaryWindow
	}
	secondaryResp := usage.RateLimit.SecondaryWindow
	if secondaryResp == nil {
		secondaryResp = usage.SecondaryWindow
	}

	primaryWin := convertWindow(primaryResp)
	secondaryWin := convertWindow(secondaryResp)

	group := provider.Group{
		Name:      "OpenAI (Codex)",
		Windows:   map[string]*provider.Window{},
		Primary:   primaryWin,
		Secondary: secondaryWin,
	}
	if primaryWin != nil {
		group.Windows["5h"] = primaryWin
	}
	if secondaryWin != nil {
		group.Windows["1w"] = secondaryWin
	}

	return &provider.UsageStatus{
		Provider:  p.Name(),
		Groups:    []provider.Group{group},
		Primary:   primaryWin,
		Secondary: secondaryWin,
	}, nil
}

// FetchCredits reads the reload-token endpoint. It is a separate call so a
// normal status fetch stays at one request, and a credits failure can never
// discard quota data that already arrived.
func (p *Provider) FetchCredits(ctx context.Context) ([]provider.Credit, error) {
	endpoint := p.creditsEndpoint
	if endpoint == "" {
		endpoint = DefaultCreditsEndpoint
	}

	var response creditsResponse
	if err := getJSON(ctx, p.client, endpoint, p.token.Raw(), &response); err != nil {
		return nil, err
	}

	items := creditsFrom(response)
	credits := make([]provider.Credit, 0, len(items))
	for _, item := range items {
		var expires time.Time
		if item.ExpiresAt != "" {
			if parsed, err := time.Parse(time.RFC3339Nano, item.ExpiresAt); err == nil {
				expires = parsed
			} else if parsed, err := time.Parse(time.RFC3339, item.ExpiresAt); err == nil {
				expires = parsed
			}
		}
		credits = append(credits, provider.Credit{Status: item.Status, ExpiresAt: expires})
	}
	return credits, nil
}
