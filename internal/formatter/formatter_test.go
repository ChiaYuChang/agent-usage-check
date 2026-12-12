package formatter

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"agent-usage-check/internal/provider"
)

func intPtr(v int) *int {
	return &v
}

func TestReportShowsUsageAndCreditExpiry(t *testing.T) {
	now := time.Date(2026, time.August, 1, 12, 0, 0, 0, time.UTC)
	st := &provider.UsageStatus{
		Provider: "openai",
		Primary:  &provider.Window{UsedPercent: intPtr(3)},
		Credits: []provider.Credit{{
			Status:    "available",
			ExpiresAt: time.Date(2026, time.August, 13, 1, 31, 24, 0, time.UTC),
		}},
	}
	report := Report(st, now, DisplayOptions{RemainingChar: "#", UsedChar: "-"})
	for _, expected := range []string{
		"Query time: 2026-08-01 12:00",
		"5h: 97% remaining, 3% used",
		"[###########################-]",
		"1w: N/A",
		"- #001: Expires in 11d 13h 31m",
	} {
		if !strings.Contains(report, expected) {
			t.Errorf("report does not contain %q:\n%s", expected, report)
		}
	}
}

func TestReportAgy(t *testing.T) {
	now := time.Date(2026, time.August, 1, 12, 0, 0, 0, time.UTC)
	reset5h := now.Add(2 * time.Hour)
	reset1w := now.Add(48 * time.Hour)
	st := &provider.UsageStatus{
		Provider: "agy",
		Groups: []provider.Group{
			{
				Name:        "Gemini Models",
				Description: "Gemini Flash, Gemini Pro",
				Windows: map[string]*provider.Window{
					"5h": {
						RemainingPercent: intPtr(50),
						ResetTime:        &reset5h,
					},
					"1w": {
						RemainingPercent: intPtr(80),
						ResetTime:        &reset1w,
					},
				},
			},
		},
	}
	report := Report(st, now, DisplayOptions{RemainingChar: "#", UsedChar: "-"})
	if !strings.Contains(report, "Antigravity (AGY) Usage") {
		t.Errorf("report missing AGY header:\n%s", report)
	}
	if !strings.Contains(report, "Query time: 2026-08-01 12:00") {
		t.Errorf("report missing query time:\n%s", report)
	}
	if !strings.Contains(report, "[Gemini Models]") {
		t.Errorf("report missing group name:\n%s", report)
	}
	if !strings.Contains(report, "5h: 50% remaining, 50% used") {
		t.Errorf("report missing 5h details:\n%s", report)
	}
}

func TestReportOpencodeGo(t *testing.T) {
	now := time.Date(2026, time.August, 1, 12, 0, 0, 0, time.UTC)
	st := &provider.UsageStatus{
		Provider:  "opencode-go",
		Primary:   &provider.Window{RemainingPercent: intPtr(93)},
		Secondary: &provider.Window{RemainingPercent: intPtr(87)},
		Groups: []provider.Group{
			{
				Name: "OpenCode Go",
				Windows: map[string]*provider.Window{
					"rolling": {RemainingPercent: intPtr(93)},
					"weekly":  {RemainingPercent: intPtr(87)},
					"monthly": {RemainingPercent: intPtr(99)},
				},
			},
		},
	}
	report := Report(st, now, DisplayOptions{RemainingChar: "#", UsedChar: "-"})
	if !strings.Contains(report, "OpenCode Go Usage") {
		t.Errorf("report missing OpenCode Go header:\n%s", report)
	}
	if !strings.Contains(report, "Query time: 2026-08-01 12:00") {
		t.Errorf("report missing query time:\n%s", report)
	}
	if !strings.Contains(report, "5h: 93% remaining, 7% used") {
		t.Errorf("report missing 5h details:\n%s", report)
	}
	if !strings.Contains(report, "1w: 87% remaining, 13% used") {
		t.Errorf("report missing 1w details:\n%s", report)
	}
	if !strings.Contains(report, "1m: 99% remaining, 1% used") {
		t.Errorf("report missing 1m details:\n%s", report)
	}
}

func TestSimpleStatus(t *testing.T) {
	st := &provider.UsageStatus{
		Primary:   &provider.Window{RemainingPercent: intPtr(97)},
		Secondary: &provider.Window{RemainingPercent: intPtr(40)},
	}
	const icon = "󰫣"
	out := SimpleStatus(st, provider.OK(), DisplayOptions{
		Mode: "remaining",
		Icon: icon,
	})
	want := fmt.Sprintf(DefaultTextFormat, icon, " 97%", " 40%")
	if out.Text != want || out.Alt != "available" {
		t.Errorf("unexpected simple output: %+v, want text %q", out, want)
	}
}

func TestSimpleStatusFixedWidth(t *testing.T) {
	const icon = "󰫣"
	full := SimpleStatus(&provider.UsageStatus{
		Primary:   &provider.Window{RemainingPercent: intPtr(100)},
		Secondary: &provider.Window{RemainingPercent: intPtr(7)},
	}, provider.OK(), DisplayOptions{Mode: "remaining", Icon: icon}).Text
	na := SimpleStatus(nil, provider.Status{Code: provider.StatusNetworkError}, DisplayOptions{Mode: "remaining", Icon: icon}).Text

	wantFull := fmt.Sprintf(DefaultTextFormat, icon, "100%", "  7%")
	wantNA := fmt.Sprintf(DefaultTextFormat, icon, "N/A ", "N/A ")
	if full != wantFull {
		t.Errorf("unexpected full output: %q, want %q", full, wantFull)
	}
	if na != wantNA {
		t.Errorf("unexpected N/A output: %q, want %q", na, wantNA)
	}
	if len([]rune(full)) != len([]rune(na)) {
		t.Errorf("length mismatch: %q (%d) vs %q (%d)",
			full, len([]rune(full)), na, len([]rune(na)))
	}

	noIcon := SimpleStatus(&provider.UsageStatus{
		Primary: &provider.Window{RemainingPercent: intPtr(93)},
	}, provider.OK(), DisplayOptions{Mode: "remaining"}).Text
	wantNoIcon := fmt.Sprintf(DefaultTextFormat, "", " 93%", "N/A ")
	if noIcon != wantNoIcon {
		t.Errorf("unexpected no-icon output: %q, want %q", noIcon, wantNoIcon)
	}
}

func TestSimpleStatusCustomFormat(t *testing.T) {
	st := &provider.UsageStatus{
		Primary:   &provider.Window{RemainingPercent: intPtr(93)},
		Secondary: &provider.Window{RemainingPercent: intPtr(87)},
	}
	out := SimpleStatus(st, provider.OK(), DisplayOptions{
		Mode:       "remaining",
		TextFormat: "%s|%s|%s",
	})
	if out.Text != "| 93%| 87%" {
		t.Errorf("unexpected custom format output: %q", out.Text)
	}
}

func TestEmitWritesSelectedFormat(t *testing.T) {
	st := &provider.UsageStatus{Primary: &provider.Window{RemainingPercent: intPtr(74)}}

	tests := []struct {
		format Format
		want   string
	}{
		{FormatJSON, `"remaining":[{"5h":74}]`},
		{FormatSimple, `"text":`},
		{FormatText, " 74%"},
		{FormatHuman, "Query time:"},
	}

	for _, tc := range tests {
		var out, errOut bytes.Buffer
		if err := Emit(&out, &errOut, "openai", st, provider.OK(), DisplayOptions{Format: tc.format}); err != nil {
			t.Fatalf("%s: %v", tc.format, err)
		}
		if !strings.Contains(out.String(), tc.want) {
			t.Errorf("%s output = %q, want %q", tc.format, out.String(), tc.want)
		}
		if errOut.Len() != 0 {
			t.Errorf("%s wrote to stderr: %q", tc.format, errOut.String())
		}
	}
}

func TestEmitFailureKeepsStdoutValid(t *testing.T) {
	status := provider.Status{Code: provider.StatusRateLimited, Details: "HTTP 429, retry after 42s"}

	for _, format := range []Format{FormatJSON, FormatSimple, FormatText} {
		var out, errOut bytes.Buffer
		err := Emit(&out, &errOut, "opencode-go", nil, status, DisplayOptions{Format: format})
		if !errors.Is(err, ErrReported) {
			t.Fatalf("%s: error = %v, want ErrReported", format, err)
		}
		if out.Len() == 0 {
			t.Errorf("%s: stdout must still carry output", format)
		}
		got := errOut.String()
		for _, want := range []string{"RATE_LIMITED", "retry after 42s"} {
			if !strings.Contains(got, want) {
				t.Errorf("%s stderr = %q, missing %q", format, got, want)
			}
		}
	}
}

func TestEmitFailureJSONIsParseable(t *testing.T) {
	var out, errOut bytes.Buffer
	status := provider.Status{Code: provider.StatusUnauthorized, Details: "HTTP 401, credential rejected"}
	_ = Emit(&out, &errOut, "opencode-go", nil, status, DisplayOptions{Format: FormatJSON})

	var decoded map[string]any
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatalf("stdout is not valid JSON: %v (%q)", err, out.String())
	}
	if decoded["provider"] != "opencode-go" {
		t.Errorf("provider = %v, want the failing provider", decoded["provider"])
	}
	if strings.Contains(out.String(), "\"remaining\"") {
		t.Errorf("failure must not emit an array: %s", out.String())
	}
}

func TestReportHonoursTimeLayout(t *testing.T) {
	now := time.Date(2026, time.August, 1, 12, 34, 0, 0, time.UTC)
	st := &provider.UsageStatus{Provider: "openai", Primary: &provider.Window{RemainingPercent: intPtr(50)}}

	got := Report(st, now, DisplayOptions{RemainingChar: "#", UsedChar: "-", TimeLayout: "15:04"})
	if !strings.Contains(got, "Query time: 12:34") {
		t.Errorf("custom layout ignored:\n%s", got)
	}

	got = Report(st, now, DisplayOptions{RemainingChar: "#", UsedChar: "-"})
	if !strings.Contains(got, "Query time: 2026-08-01 12:34") {
		t.Errorf("default layout wrong:\n%s", got)
	}
}

// TestEmitRejectsUnknownFormat: an invalid Format must be an error, not a silent
// fallback to another shape.
func TestEmitRejectsUnknownFormat(t *testing.T) {
	for _, format := range []Format{"", "ashell", "yaml"} {
		var out, errOut bytes.Buffer
		err := Emit(&out, &errOut, "openai", &provider.UsageStatus{}, provider.OK(), DisplayOptions{Format: format})
		if err == nil {
			t.Errorf("Emit(format=%q) = nil, want an error", format)
		}
		if out.Len() != 0 {
			t.Errorf("Emit(format=%q) wrote %q", format, out.String())
		}
	}
}
