package formatter

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agent-usage-check/internal/provider"
)

func marshal(t *testing.T, out JSONOutput) string {
	t.Helper()
	blob, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(blob)
}

func opencodeFixture() *provider.UsageStatus {
	rolling := &provider.Window{RemainingPercent: intPtr(93)}
	weekly := &provider.Window{RemainingPercent: intPtr(87)}
	monthly := &provider.Window{RemainingPercent: intPtr(99)}
	return &provider.UsageStatus{
		Provider:  "opencode-go",
		Primary:   rolling,
		Secondary: weekly,
		Groups: []provider.Group{{
			Name:      "OpenCode Go",
			Primary:   rolling,
			Secondary: weekly,
			Windows:   map[string]*provider.Window{"5h": rolling, "rolling": rolling, "1w": weekly, "weekly": weekly, "monthly": monthly},
		}},
	}
}

func agyFixture() *provider.UsageStatus {
	return &provider.UsageStatus{
		Provider: "agy",
		Groups: []provider.Group{
			{Name: "Gemini Models", Windows: map[string]*provider.Window{
				"5h": {RemainingPercent: intPtr(100)},
				"1w": {RemainingPercent: intPtr(1)},
			}},
			{Name: "Claude and GPT models", Windows: map[string]*provider.Window{
				"5h": {RemainingPercent: intPtr(100)},
				"1w": {RemainingPercent: intPtr(50)},
			}},
		},
	}
}

func openaiFixture() *provider.UsageStatus {
	return &provider.UsageStatus{
		Provider:  "openai",
		Primary:   &provider.Window{RemainingPercent: intPtr(63)},
		Secondary: &provider.Window{RemainingPercent: intPtr(78)},
	}
}

func TestNewJSONModeSelectsOneArray(t *testing.T) {
	remaining := NewJSON("opencode-go", opencodeFixture(), provider.OK(), DisplayOptions{Mode: "remaining"})
	if remaining.Remaining == nil || remaining.Usage != nil {
		t.Errorf("remaining mode must fill only Remaining: %+v", remaining)
	}
	if got := marshal(t, remaining); !strings.Contains(got, `"remaining":[`) || strings.Contains(got, `"usage"`) {
		t.Errorf("output = %s", got)
	}

	used := NewJSON("opencode-go", opencodeFixture(), provider.OK(), DisplayOptions{Mode: "used"})
	if used.Usage == nil || used.Remaining != nil {
		t.Errorf("used mode must fill only Usage: %+v", used)
	}
	if got := marshal(t, used); !strings.Contains(got, `"usage":[`) || strings.Contains(got, `"remaining"`) {
		t.Errorf("output = %s", got)
	}

	// An unset or unknown mode falls back to remaining.
	for _, mode := range []string{"", "bogus"} {
		out := NewJSON("opencode-go", opencodeFixture(), provider.OK(), DisplayOptions{Mode: mode})
		if out.Remaining == nil || out.Usage != nil {
			t.Errorf("mode %q must fall back to remaining", mode)
		}
	}
}

func TestNewJSONPercentages(t *testing.T) {
	out := NewJSON("opencode-go", opencodeFixture(), provider.OK(), DisplayOptions{Mode: "remaining"})
	if len(out.Remaining) != 1 {
		t.Fatalf("expected one group, got %d", len(out.Remaining))
	}
	want := Window{FiveH: intPtr(93), Weekly: intPtr(87), Monthly: intPtr(99)}
	if !equalWindow(out.Remaining[0], want) {
		t.Errorf("Remaining = %+v, want %+v", out.Remaining[0], want)
	}

	used := NewJSON("opencode-go", opencodeFixture(), provider.OK(), DisplayOptions{Mode: "used"})
	wantUsed := Window{FiveH: intPtr(7), Weekly: intPtr(13), Monthly: intPtr(1)}
	if !equalWindow(used.Usage[0], wantUsed) {
		t.Errorf("Usage = %+v, want %+v", used.Usage[0], wantUsed)
	}
}

func TestNewJSONAgyMultipleGroups(t *testing.T) {
	out := NewJSON("agy", agyFixture(), provider.OK(), DisplayOptions{Mode: "remaining"})
	if len(out.Remaining) != 2 {
		t.Fatalf("expected two groups, got %d", len(out.Remaining))
	}
	if out.Remaining[0].Group != "Gemini Models" || out.Remaining[1].Group != "Claude and GPT models" {
		t.Errorf("group names out of order: %+v", out.Remaining)
	}
	if *out.Remaining[0].Weekly != 1 || *out.Remaining[1].Weekly != 50 {
		t.Errorf("weekly values wrong: %+v", out.Remaining)
	}
	if out.Remaining[0].Monthly != nil {
		t.Error("agy must not report a monthly window")
	}
}

func TestNewJSONOpenAISingleGroupDropsLabel(t *testing.T) {
	out := NewJSON("openai", openaiFixture(), provider.OK(), DisplayOptions{Mode: "remaining"})
	if len(out.Remaining) != 1 {
		t.Fatalf("expected one group, got %d", len(out.Remaining))
	}
	if out.Remaining[0].Group != "" {
		t.Errorf("unnamed group should omit the label, got %q", out.Remaining[0].Group)
	}
	if got := marshal(t, out); strings.Contains(got, `"group"`) {
		t.Errorf("single group leaked a group key: %s", got)
	}
	if *out.Remaining[0].FiveH != 63 || *out.Remaining[0].Weekly != 78 {
		t.Errorf("percentages wrong: %+v", out.Remaining[0])
	}
}

func TestNewJSONFailureOmitsArrays(t *testing.T) {
	status := provider.Status{Code: provider.StatusRateLimited, Details: "HTTP 429, retry after 42s"}
	out := NewJSON("opencode-go", nil, status, DisplayOptions{Mode: "remaining"})

	got := marshal(t, out)
	for _, unwanted := range []string{`"usage"`, `"remaining"`, "null"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("failure output must not contain %s: %s", unwanted, got)
		}
	}
	for _, want := range []string{`"provider":"opencode-go"`, `"code":"RATE_LIMITED"`, `"details":"HTTP 429, retry after 42s"`} {
		if !strings.Contains(got, want) {
			t.Errorf("output %s missing %s", got, want)
		}
	}
}

func TestNewJSONSuccessWithoutWindowsOmitsArrays(t *testing.T) {
	st := &provider.UsageStatus{Provider: "agy", Groups: []provider.Group{{Name: "empty"}}}
	got := marshal(t, NewJSON("agy", st, provider.OK(), DisplayOptions{}))
	if strings.Contains(got, `"usage"`) || strings.Contains(got, `"remaining"`) || strings.Contains(got, "null") {
		t.Errorf("output = %s", got)
	}
	if !strings.Contains(got, `"status":{"code":"OK"}`) {
		t.Errorf("status missing: %s", got)
	}
}

func TestNewJSONStatusDetailsOmittedWhenEmpty(t *testing.T) {
	got := marshal(t, NewJSON("agy", nil, provider.OK(), DisplayOptions{}))
	if strings.Contains(got, "details") {
		t.Errorf("empty details must be omitted: %s", got)
	}
	if !strings.Contains(got, `"status":{"code":"OK"}`) {
		t.Errorf("status shape wrong: %s", got)
	}
}

func TestNewJSONNormalisesZeroStatus(t *testing.T) {
	out := NewJSON("agy", nil, provider.Status{}, DisplayOptions{})
	if out.Status.Code != provider.StatusInternal {
		t.Errorf("zero status code = %q, want INTERNAL", out.Status.Code)
	}
}

func TestNewJSONSkipsEmptyGroups(t *testing.T) {
	st := &provider.UsageStatus{
		Provider: "agy",
		Groups: []provider.Group{
			{Name: "empty"},
			{Name: "with data", Windows: map[string]*provider.Window{"5h": {RemainingPercent: intPtr(50)}}},
		},
	}
	out := NewJSON("agy", st, provider.OK(), DisplayOptions{Mode: "remaining"})
	if len(out.Remaining) != 1 || out.Remaining[0].Group != "with data" {
		t.Errorf("empty groups were not skipped: %+v", out.Remaining)
	}
}

// TestJSONNilSafety pins the encoding/json v1 pitfalls for every field shape.
// v1's omitempty tests nil for pointers and zero-ness (length for slices) for
// values, so the declaration of each field is what guarantees the shape:
//
//   - slices: omitempty, unselected stays nil -> the key disappears
//   - *int:   omitempty, nil means "absent" but &0 is a real value (fully used)
//   - string: omitempty, "" means "absent" and can never emit an empty string
//
// A *string for Group would add a failure mode: omitempty checks only nil, so a
// pointer to "" would emit "group":"".
func TestJSONNilSafety(t *testing.T) {
	fullyUsed := &provider.UsageStatus{Primary: &provider.Window{RemainingPercent: intPtr(0)}}

	cases := []struct {
		name        string
		provider    string
		st          *provider.UsageStatus
		status      provider.Status
		mode        string
		wantKey     string
		wantGrouped bool
	}{
		{"openai remaining", "openai", openaiFixture(), provider.OK(), "remaining", `"remaining"`, false},
		{"openai used", "openai", openaiFixture(), provider.OK(), "used", `"usage"`, false},
		{"opencode-go remaining", "opencode-go", opencodeFixture(), provider.OK(), "remaining", `"remaining"`, false},
		{"agy multiple groups", "agy", agyFixture(), provider.OK(), "remaining", `"remaining"`, true},
		{"fully used window", "openai", fullyUsed, provider.OK(), "remaining", `"remaining"`, false},
		{"fetch failure", "opencode-go", nil, provider.Status{Code: provider.StatusUnauthorized}, "remaining", "", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := marshal(t, NewJSON(tc.provider, tc.st, tc.status, DisplayOptions{Mode: tc.mode}))

			if strings.Contains(got, "null") {
				t.Errorf("output must never contain null: %s", got)
			}
			if strings.Contains(got, `"group":""`) {
				t.Errorf("an absent group must be omitted, not empty: %s", got)
			}

			hasUsage := strings.Contains(got, `"usage"`)
			hasRemaining := strings.Contains(got, `"remaining"`)
			if hasUsage && hasRemaining {
				t.Errorf("both arrays present at once: %s", got)
			}
			switch tc.wantKey {
			case `"usage"`:
				if !hasUsage || hasRemaining {
					t.Errorf("want only usage: %s", got)
				}
			case `"remaining"`:
				if !hasRemaining || hasUsage {
					t.Errorf("want only remaining: %s", got)
				}
			default:
				if hasUsage || hasRemaining {
					t.Errorf("want neither array: %s", got)
				}
			}

			if grouped := strings.Contains(got, `"group"`); grouped != tc.wantGrouped {
				t.Errorf("group presence = %v, want %v: %s", grouped, tc.wantGrouped, got)
			}
			if !strings.Contains(got, `"status":{"code":`) {
				t.Errorf("status missing: %s", got)
			}
		})
	}

	// A 0% remaining window is meaningful and must survive omitempty.
	got := marshal(t, NewJSON("openai", fullyUsed, provider.OK(), DisplayOptions{Mode: "remaining"}))
	if !strings.Contains(got, `"remaining":[{"5h":0}]`) {
		t.Errorf("a fully used window lost its zero: %s", got)
	}
}

func equalWindow(a, b Window) bool {
	return a.Group == b.Group &&
		equalIntPtr(a.FiveH, b.FiveH) &&
		equalIntPtr(a.Weekly, b.Weekly) &&
		equalIntPtr(a.Monthly, b.Monthly)
}

func equalIntPtr(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// TestNewJSONSkipsWindowsWithoutPercentages is the R3 regression: a window
// object that carries no percentage must not become an empty row that claims a
// successful fetch with no quota data.
func TestNewJSONSkipsWindowsWithoutPercentages(t *testing.T) {
	zeroReset := time.Duration(0)
	st := &provider.UsageStatus{
		Provider: "opencode-go",
		Groups: []provider.Group{{
			Name: "OpenCode Go",
			Windows: map[string]*provider.Window{
				"5h": {},
				"1w": {ResetAfter: &zeroReset},
			},
		}},
	}

	out := NewJSON("opencode-go", st, provider.OK(), DisplayOptions{Mode: "remaining"})
	if len(out.Remaining) != 0 {
		t.Errorf("Remaining = %+v, want no rows", out.Remaining)
	}

	got := marshal(t, out)
	if strings.Contains(got, `"remaining"`) {
		t.Errorf("an empty window produced a row: %s", got)
	}
	if !strings.Contains(got, `"status":{"code":"OK"}`) {
		t.Errorf("status missing: %s", got)
	}
}

// TestNewJSONProjectsResetTimestamps covers the gap this closed: the detail report
// showed "Reset in:", while the JSON dropped the information entirely.
func TestNewJSONProjectsResetTimestamps(t *testing.T) {
	fiveHourReset := time.Date(2026, time.December, 12, 9, 29, 20, 0, time.UTC)
	weeklyReset := time.Date(2026, time.December, 14, 0, 0, 0, 0, time.UTC)

	st := &provider.UsageStatus{
		Provider: "opencode-go",
		Primary: &provider.Window{
			RemainingPercent: intPtr(97),
			ResetTime:        &fiveHourReset,
		},
		Secondary: &provider.Window{
			RemainingPercent: intPtr(90),
			ResetTime:        &weeklyReset,
		},
		Groups: []provider.Group{{
			Name: "OpenCode Go",
			Windows: map[string]*provider.Window{
				"5h": {RemainingPercent: intPtr(97), ResetTime: &fiveHourReset},
				"1w": {RemainingPercent: intPtr(90), ResetTime: &weeklyReset},
			},
		}},
	}

	out := NewJSON("opencode-go", st, provider.OK(), DisplayOptions{Mode: "remaining", Reset: ResetAbsolute})
	if out.Remaining[0].Reset == nil {
		t.Fatalf("no reset projected: %+v", out.Remaining[0])
	}
	if got := *out.Remaining[0].Reset.FiveH; got != "2026-12-12T09:29:20Z" {
		t.Errorf("5h reset = %q", got)
	}
	if got := *out.Remaining[0].Reset.Weekly; got != "2026-12-14T00:00:00Z" {
		t.Errorf("1w reset = %q", got)
	}
	if out.Remaining[0].Reset.Monthly != nil {
		t.Error("a window with no reset time must be omitted")
	}

	// The used projection carries the same information.
	used := NewJSON("opencode-go", st, provider.OK(), DisplayOptions{Mode: "used", Reset: ResetAbsolute})
	if used.Usage[0].Reset == nil || *used.Usage[0].Reset.FiveH != "2026-12-12T09:29:20Z" {
		t.Errorf("used projection lost the reset: %+v", used.Usage[0].Reset)
	}

	blob := marshal(t, out)
	if !strings.Contains(blob, `"reset":{"5h":"2026-12-12T09:29:20Z","1w":"2026-12-14T00:00:00Z"}`) {
		t.Errorf("output = %s", blob)
	}
}

// TestNewJSONNormalisesResetToUTC keeps the output independent of the machine zone.
func TestNewJSONNormalisesResetToUTC(t *testing.T) {
	zone := time.FixedZone("UTC+8", 8*3600)
	reset := time.Date(2026, time.December, 12, 17, 29, 20, 0, zone)

	st := &provider.UsageStatus{
		Primary: &provider.Window{RemainingPercent: intPtr(50), ResetTime: &reset},
	}
	out := NewJSON("openai", st, provider.OK(), DisplayOptions{Mode: "remaining", Reset: ResetAbsolute})
	if got := *out.Remaining[0].Reset.FiveH; got != "2026-12-12T09:29:20Z" {
		t.Errorf("reset = %q, want the same instant in UTC", got)
	}
}

func TestNewJSONOmitsResetWhenUnknown(t *testing.T) {
	zero := time.Time{}
	st := &provider.UsageStatus{
		Primary: &provider.Window{RemainingPercent: intPtr(50), ResetTime: &zero},
	}
	out := NewJSON("openai", st, provider.OK(), DisplayOptions{Mode: "remaining"})

	blob := marshal(t, out)
	if strings.Contains(blob, `"reset"`) {
		t.Errorf("a zero reset time produced a reset object: %s", blob)
	}
	if strings.Contains(blob, "null") {
		t.Errorf("output contains null: %s", blob)
	}
}

// TestNewJSONRelativeReset is the display.reset option: a countdown instead of a
// timestamp, derived from the provider's own duration so no clock is involved.
func TestNewJSONRelativeReset(t *testing.T) {
	after := 4*time.Hour + 53*time.Minute
	reset := time.Now().Add(after)

	st := &provider.UsageStatus{
		Provider: "opencode-go",
		Groups: []provider.Group{{
			Name: "OpenCode Go",
			Windows: map[string]*provider.Window{
				"5h": {RemainingPercent: intPtr(97), ResetAfter: &after, ResetTime: &reset},
			},
		}},
	}

	out := NewJSON("opencode-go", st, provider.OK(), DisplayOptions{Mode: "remaining", Reset: ResetRelative})
	if out.Remaining[0].Reset == nil || out.Remaining[0].Reset.FiveH == nil {
		t.Fatalf("no relative reset: %+v", out.Remaining[0].Reset)
	}
	if got := *out.Remaining[0].Reset.FiveH; got != "4h53m0s" {
		t.Errorf("relative reset = %q, want 4h53m0s", got)
	}

	// An elapsed window is omitted rather than shown as a negative countdown.
	elapsed := -time.Minute
	st.Groups[0].Windows["5h"].ResetAfter = &elapsed
	out = NewJSON("opencode-go", st, provider.OK(), DisplayOptions{Mode: "remaining", Reset: ResetRelative})
	if out.Remaining[0].Reset != nil {
		t.Errorf("an elapsed window still reported a reset: %+v", out.Remaining[0].Reset)
	}
}

// TestReportResetModes: the human report shows a countdown or a local timestamp.
func TestReportResetModes(t *testing.T) {
	after := 4*time.Hour + 53*time.Minute
	reset := time.Date(2026, time.December, 12, 18, 26, 0, 0, time.UTC)
	st := &provider.UsageStatus{
		Provider: "openai",
		Primary:  &provider.Window{RemainingPercent: intPtr(80), ResetAfter: &after, ResetTime: &reset},
	}

	relative := Report(st, time.Now(), DisplayOptions{RemainingChar: "#", UsedChar: "-", Reset: ResetRelative})
	if !strings.Contains(relative, "Reset in: 4h 53m") {
		t.Errorf("relative report:\n%s", relative)
	}

	// An elapsed window must not claim it is about to reset.
	for name, after := range map[string]time.Duration{
		"zero":          0,
		"negative":      -time.Minute,
		"negative days": -72 * time.Hour,
	} {
		elapsed := &provider.UsageStatus{
			Provider: "openai",
			Primary:  &provider.Window{RemainingPercent: intPtr(80), ResetAfter: &after, ResetTime: &reset},
		}
		out := Report(elapsed, time.Now(), DisplayOptions{RemainingChar: "#", UsedChar: "-", Reset: ResetRelative})
		if strings.Contains(out, "Reset in:") {
			t.Errorf("%s: elapsed window still shows a countdown:\n%s", name, out)
		}
	}

	// A positive sub-minute countdown is still worth showing.
	soon := 30 * time.Second
	imminent := &provider.UsageStatus{Provider: "openai", Primary: &provider.Window{RemainingPercent: intPtr(80), ResetAfter: &soon}}
	out := Report(imminent, time.Now(), DisplayOptions{RemainingChar: "#", UsedChar: "-", Reset: ResetRelative})
	if !strings.Contains(out, "Reset in: less than 1m") {
		t.Errorf("sub-minute countdown dropped:\n%s", out)
	}

	absolute := Report(st, time.Now(), DisplayOptions{
		RemainingChar: "#", UsedChar: "-", Reset: ResetAbsolute, TimeLayout: "2006-01-02 15:04",
	})
	if !strings.Contains(absolute, "Reset at: ") {
		t.Errorf("absolute report:\n%s", absolute)
	}
	if strings.Contains(absolute, "Reset in:") {
		t.Errorf("absolute report still shows a countdown:\n%s", absolute)
	}
}

// TestUnusedWindowHasNoReset pins the semantic rule: a window at 0% used has not
// started its timer, so a reset time — however the provider reports it — carries no
// information. agy signals this with the Unix epoch; the rule belongs here so every
// provider behaves the same and the report and JSON agree.
func TestUnusedWindowHasNoReset(t *testing.T) {
	future := time.Now().Add(5 * time.Hour)
	after := 5 * time.Hour

	st := &provider.UsageStatus{
		Provider: "agy",
		Groups: []provider.Group{{
			Name: "Unused",
			Windows: map[string]*provider.Window{
				"5h": {RemainingPercent: intPtr(100), ResetTime: &future, ResetAfter: &after},
				"1w": {RemainingPercent: intPtr(99), ResetTime: &future, ResetAfter: &after},
			},
		}},
	}

	for _, mode := range []string{ResetRelative, ResetAbsolute} {
		out := NewJSON("agy", st, provider.OK(), DisplayOptions{Mode: "remaining", Reset: mode})
		if len(out.Remaining) != 1 {
			t.Fatalf("mode %s: rows = %d", mode, len(out.Remaining))
		}
		if out.Remaining[0].Reset == nil {
			t.Fatalf("mode %s: the used window lost its reset", mode)
		}
		if out.Remaining[0].Reset.FiveH != nil {
			t.Errorf("mode %s: an unused window reported a reset: %q", mode, *out.Remaining[0].Reset.FiveH)
		}
		if out.Remaining[0].Reset.Weekly == nil {
			t.Errorf("mode %s: a used window kept no reset", mode)
		}
	}

	report := Report(st, time.Now(), DisplayOptions{RemainingChar: "#", UsedChar: "-", Reset: ResetRelative})
	if strings.Count(report, "Reset in:") != 1 {
		t.Errorf("the report should show exactly one reset line:\n%s", report)
	}
}

// TestCalendarWindowKeepsItsReset is the billing-period exception: opencode's 1m
// window ends on a fixed date, so it has a reset even when nothing has been used.
func TestCalendarWindowKeepsItsReset(t *testing.T) {
	monthlyReset := time.Now().Add(28 * 24 * time.Hour)
	monthlyAfter := 28 * 24 * time.Hour

	st := &provider.UsageStatus{
		Provider: "opencode-go",
		Groups: []provider.Group{{
			Name: "OpenCode Go",
			Windows: map[string]*provider.Window{
				"5h": {RemainingPercent: intPtr(100), ResetTime: &monthlyReset, ResetAfter: &monthlyAfter},
				"1m": {RemainingPercent: intPtr(100), ResetTime: &monthlyReset, ResetAfter: &monthlyAfter, Calendar: true},
			},
		}},
	}

	for _, mode := range []string{ResetRelative, ResetAbsolute} {
		out := NewJSON("opencode-go", st, provider.OK(), DisplayOptions{Mode: "remaining", Reset: mode})
		if len(out.Remaining) != 1 || out.Remaining[0].Reset == nil {
			t.Fatalf("mode %s: no reset: %+v", mode, out.Remaining)
		}
		if out.Remaining[0].Reset.Monthly == nil {
			t.Errorf("mode %s: the billing window lost its reset", mode)
		}
		if out.Remaining[0].Reset.FiveH != nil {
			t.Errorf("mode %s: the unused rolling window kept a reset", mode)
		}
	}

	report := Report(st, time.Now(), DisplayOptions{RemainingChar: "#", UsedChar: "-", Reset: ResetRelative})
	if strings.Count(report, "Reset in:") != 1 {
		t.Errorf("only the billing window should show a countdown:\n%s", report)
	}
}
