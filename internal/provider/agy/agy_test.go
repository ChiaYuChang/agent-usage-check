package agy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-usage-check/internal/provider"
)

const sampleAgyJSON = `{
  "conversation_id": "",
  "status": "SUCCESS",
  "response": "Gemini Models\tWeekly Limit Remaining\t66%\t2026-08-27T12:39:39Z\n",
  "duration_seconds": 0,
  "num_turns": 0,
  "command": {
    "name": "usage",
    "data": {
      "description": "Rate limits description",
      "groups": [
        {
          "name": "Gemini Models",
          "description": "Gemini Flash, Gemini Pro",
          "buckets": [
            {
              "id": "gemini-weekly",
              "name": "Weekly Limit Remaining",
              "window": "weekly",
              "remaining_fraction": 0.6559,
              "reset_time": "2026-08-27T12:39:39Z"
            },
            {
              "id": "gemini-5h",
              "name": "Five Hour Limit Remaining",
              "window": "5h",
              "remaining_fraction": 0.1862,
              "reset_time": "2026-08-24T18:40:55Z"
            }
          ]
        },
        {
          "name": "Claude and GPT models",
          "description": "Claude Opus, Claude Sonnet",
          "buckets": [
            {
              "id": "3p-weekly",
              "name": "Weekly Limit Remaining",
              "window": "weekly",
              "remaining_fraction": 0.6606,
              "reset_time": "2026-08-26T12:22:28Z"
            },
            {
              "id": "3p-5h",
              "name": "Five Hour Limit Remaining",
              "window": "5h",
              "remaining_fraction": 1.0,
              "reset_time": "2026-08-24T21:33:08Z"
            }
          ]
        }
      ]
    }
  }
}`

func TestAgyFetchUsage(t *testing.T) {
	p, _ := New(Options{Exec: "agy"})
	p.ExecCommand = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return []byte(sampleAgyJSON), nil
	}

	st, err := p.FetchUsage(context.Background())
	if err != nil {
		t.Fatalf("FetchUsage failed: %v", err)
	}

	if st.Provider != "agy" {
		t.Errorf("Provider = %q, want agy", st.Provider)
	}

	if len(st.Groups) != 2 {
		t.Fatalf("len(Groups) = %d, want 2", len(st.Groups))
	}

	// Primary window (5h) for first group (Gemini Models)
	rem5h, ok := provider.Percentage(st.Primary)
	if !ok || rem5h != 19 {
		t.Errorf("Primary 5h = (%d, %t), want (19, true)", rem5h, ok)
	}

	// Secondary window (1w) for first group
	rem1w, ok := provider.Percentage(st.Secondary)
	if !ok || rem1w != 66 {
		t.Errorf("Secondary 1w = (%d, %t), want (66, true)", rem1w, ok)
	}
}

func TestAgyFetchUsageWithTargetGroup(t *testing.T) {
	p, _ := New(Options{Exec: "agy", Group: "Claude"})
	p.ExecCommand = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return []byte(sampleAgyJSON), nil
	}

	st, err := p.FetchUsage(context.Background())
	if err != nil {
		t.Fatalf("FetchUsage failed: %v", err)
	}

	// For Claude group, 5h remaining fraction is 1.0 -> 100%
	rem5h, ok := provider.Percentage(st.Primary)
	if !ok || rem5h != 100 {
		t.Errorf("Primary 5h = (%d, %t), want (100, true)", rem5h, ok)
	}
}

func TestParseBucket(t *testing.T) {
	now := time.Date(2026, 8, 24, 18, 0, 0, 0, time.UTC)
	b := bucketData{
		Window:            "5h",
		RemainingFraction: 0.5,
		ResetTime:         "2026-08-24T19:00:00Z",
	}
	win := parseBucket(b, now)
	if win.RemainingPercent == nil || *win.RemainingPercent != 50 {
		t.Fatalf("RemainingPercent = %v, want 50", win.RemainingPercent)
	}
	if win.ResetAfter == nil || *win.ResetAfter != 1*time.Hour {
		t.Fatalf("ResetAfter = %v, want 1h", win.ResetAfter)
	}
}

// TestFetchUsageClassifiesFailures is the R12 regression: the declared status
// codes must actually be produced, otherwise a consumer cannot tell an
// operational failure from an internal bug.
func TestFetchUsageClassifiesFailures(t *testing.T) {
	providerUnderTest, err := New(Options{Exec: "agy"})
	if err != nil {
		t.Fatal(err)
	}

	providerUnderTest.ExecCommand = func(context.Context, string, ...string) ([]byte, error) {
		return nil, os.ErrNotExist
	}
	_, err = providerUnderTest.FetchUsage(t.Context())
	if got := provider.StatusFrom(err).Code; got != provider.StatusExecFailed {
		t.Errorf("exec failure = %q, want EXEC_FAILED (%v)", got, err)
	}

	providerUnderTest.ExecCommand = func(context.Context, string, ...string) ([]byte, error) {
		return []byte("not json"), nil
	}
	_, err = providerUnderTest.FetchUsage(t.Context())
	if got := provider.StatusFrom(err).Code; got != provider.StatusParseFailed {
		t.Errorf("parse failure = %q, want PARSE_FAILED (%v)", got, err)
	}
}

// TestFetchUsageTimesOut pins the bound: agy verifies slowly, so a hung run must
// end with a clear message rather than blocking the status bar forever.
func TestFetchUsageTimesOut(t *testing.T) {
	p, err := New(Options{Exec: "agy", Timeout: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	p.ExecCommand = func(ctx context.Context, _ string, _ ...string) ([]byte, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}

	_, err = p.FetchUsage(t.Context())
	status := provider.StatusFrom(err)
	if status.Code != provider.StatusExecFailed {
		t.Fatalf("code = %q, want EXEC_FAILED", status.Code)
	}
	if !strings.Contains(status.Details, "did not answer within") {
		t.Errorf("details = %q, want a timeout message", status.Details)
	}
	if !strings.Contains(status.Details, "providers.agy.timeout") {
		t.Errorf("details = %q, should point at the setting to raise", status.Details)
	}
}

func TestFetchUsageParentCancelIsNotATimeout(t *testing.T) {
	p, err := New(Options{Exec: "agy", Timeout: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	p.ExecCommand = func(ctx context.Context, _ string, _ ...string) ([]byte, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}

	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		time.Sleep(10 * time.Millisecond)
		cancel()
	}()

	_, err = p.FetchUsage(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled so a Ctrl+C is not reported as a timeout", err)
	}
}

func TestNewTimeoutDefaults(t *testing.T) {
	p, err := New(Options{Exec: "agy"})
	if err != nil {
		t.Fatal(err)
	}
	if p.timeout != DefaultTimeout {
		t.Errorf("timeout = %s, want %s", p.timeout, DefaultTimeout)
	}
	if DefaultTimeout < time.Minute {
		t.Errorf("DefaultTimeout = %s, too short for a provider that verifies slowly", DefaultTimeout)
	}

	if _, err := New(Options{Exec: "agy", Timeout: -time.Second}); err == nil {
		t.Error("negative timeout accepted")
	}
}

// TestTimeoutBoundsWallTime is the regression for a subtle failure: CommandContext
// kills only the direct child, so a grandchild inheriting stdout kept reading the
// pipe open and a 1s timeout took as long as the grandchild's sleep.
func TestTimeoutBoundsWallTime(t *testing.T) {
	script := filepath.Join(t.TempDir(), "slow-agy")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nsleep 5\n"), 0o700); err != nil {
		t.Skipf("cannot write a script: %v", err)
	}

	p, err := New(Options{Exec: script, Timeout: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	_, err = p.FetchUsage(t.Context())
	elapsed := time.Since(start)

	status := provider.StatusFrom(err)
	if status.Code != provider.StatusExecFailed || !strings.Contains(status.Details, "did not answer within") {
		t.Fatalf("status = %+v, want the timeout message", status)
	}

	// Timeout plus WaitDelay plus slack: the point is that it is bounded at all.
	limit := 200*time.Millisecond + execWaitDelay + time.Second
	if elapsed > limit {
		t.Errorf("took %s, want at most %s: the timeout is not bounding wall time", elapsed, limit)
	}
}
