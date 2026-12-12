package formatter

import (
	"time"

	"agent-usage-check/internal/provider"
)

// Reset representations. The names match the configuration values; the formatter
// does not import the configuration package.
const (
	ResetRelative = "relative"
	ResetAbsolute = "absolute"
)

// Window holds one group's percentages for the known quota windows. The field
// set is fixed because every supported provider reports only these three.
type Window struct {
	// Group names the model group. It is omitted when the provider reports a
	// single group, where the provider field already identifies the source.
	Group string `json:"group,omitempty"`
	// FiveH is the rolling five-hour window.
	FiveH *int `json:"5h,omitempty"`
	// Weekly is the weekly window.
	Weekly *int `json:"1w,omitempty"`
	// Monthly is the monthly window, used by opencode-go only. It is keyed by its
	// length like the others, so every window name follows one rule.
	Monthly *int `json:"1m,omitempty"`
	// Reset carries when each of those windows resets. It is omitted when the
	// provider reports no reset time for the group.
	Reset *Resets `json:"reset,omitempty"`
}

// Resets holds one group's reset timestamps in UTC, using the same field names as
// the percentages they belong to.
type Resets struct {
	FiveH   *string `json:"5h,omitempty"`
	Weekly  *string `json:"1w,omitempty"`
	Monthly *string `json:"1m,omitempty"`
}

func (r Resets) empty() bool { return r.FiveH == nil && r.Weekly == nil && r.Monthly == nil }

// windowResetUsable reports whether a window's reset time carries any information.
//
// A rolling window that has seen no usage — 100% remaining — has not started its
// timer, so there is nothing to count down to; agy expresses exactly that by writing
// the Unix epoch. A calendar window is the exception: a billing period ends on a
// fixed date whether or not anything was used.
func windowResetUsable(window *provider.Window) bool {
	if window == nil {
		return false
	}
	if window.Calendar {
		return true
	}
	remaining, ok := provider.Percentage(window)
	return ok && remaining < 100
}

// resetOf renders a window's reset in the form display.reset selects.
//
// The absolute form uses ResetTime in UTC, so the output does not depend on the
// machine's zone. The relative form uses the provider's own ResetAfter, which keeps
// the projection free of any clock and therefore deterministic; an elapsed window is
// omitted rather than reported as a negative countdown.
func resetOf(window *provider.Window, mode string) *string {
	if !windowResetUsable(window) {
		return nil
	}

	if mode == ResetAbsolute {
		if window.ResetTime == nil || window.ResetTime.IsZero() {
			return nil
		}
		formatted := window.ResetTime.UTC().Format(time.RFC3339)
		return &formatted
	}

	// Relative uses the provider's own duration: no clock, so the projection stays
	// deterministic. Every provider that sets ResetTime also sets ResetAfter.
	if window.ResetAfter == nil {
		return nil
	}
	left := window.ResetAfter.Round(time.Second)
	if left <= 0 {
		// Already reset; a negative countdown would be noise.
		return nil
	}
	formatted := left.String()
	return &formatted
}

// JSONOutput is the structured output. Exactly one of Usage and Remaining is
// present: the one selected by display.mode. Both disappear when the fetch
// fails, which status.code signals.
type JSONOutput struct {
	Provider  string          `json:"provider"`
	Icon      string          `json:"icon"`
	Usage     []Window        `json:"usage,omitempty"`
	Remaining []Window        `json:"remaining,omitempty"`
	Status    provider.Status `json:"status"`
}

// NewJSON projects a fetch result onto the structured output. providerName is
// passed explicitly so a failed fetch still reports the provider that failed
// rather than falling back to a default.
func NewJSON(providerName string, st *provider.UsageStatus, status provider.Status, options DisplayOptions) JSONOutput {
	out := JSONOutput{
		Provider: providerName,
		Icon:     options.Icon,
		Status:   normaliseStatus(status),
	}
	if !out.Status.IsOK() || st == nil {
		return out
	}

	windows := []Window{}
	groups := groupsOf(st)
	// A single group's label would only restate the provider name, so it is
	// dropped. Keeping the rule positional (not name-based) means the label is
	// present exactly when there is something to disambiguate.
	single := len(groups) == 1

	for _, group := range groups {
		used, remaining, ok := windowsOf(group, options.Reset)
		if !ok {
			continue
		}
		if single {
			used.Group, remaining.Group = "", ""
		}
		if useRemaining(options.Mode) {
			windows = append(windows, remaining)
		} else {
			windows = append(windows, used)
		}
	}

	if useRemaining(options.Mode) {
		out.Remaining = windows
	} else {
		out.Usage = windows
	}
	return out
}

// useRemaining reports whether the caller asked for remaining percentages. Any
// value other than "used" selects remaining, so an unset mode still renders.
func useRemaining(mode string) bool { return mode != "used" }

// normaliseStatus guarantees a code: a zero Status would otherwise render as
// {"code":""}, which is always a bug.
func normaliseStatus(status provider.Status) provider.Status {
	if status.Code == "" {
		status.Code = provider.StatusInternal
	}
	return status
}

// groupsOf returns the per-group data, synthesising one group when the provider
// reports only top-level windows.
func groupsOf(st *provider.UsageStatus) []provider.Group {
	if len(st.Groups) > 0 {
		return st.Groups
	}
	return []provider.Group{{Primary: st.Primary, Secondary: st.Secondary}}
}

// windowsOf projects one group. ok is false when the group carries no window at
// all, so empty groups never appear in the output.
func windowsOf(group provider.Group, resetMode string) (used, remaining Window, ok bool) {
	fiveHour := windowFor(group, []string{"5h"}, group.Primary)
	weekly := windowFor(group, []string{"1w"}, group.Secondary)
	monthly := windowFor(group, []string{"monthly", "1m"}, nil)

	used = Window{Group: group.Name}
	remaining = Window{Group: group.Name}

	used.FiveH, remaining.FiveH = split(fiveHour)
	used.Weekly, remaining.Weekly = split(weekly)
	used.Monthly, remaining.Monthly = split(monthly)

	if resets := (Resets{
		FiveH:   resetOf(fiveHour, resetMode),
		Weekly:  resetOf(weekly, resetMode),
		Monthly: resetOf(monthly, resetMode),
	}); !resets.empty() {
		// Copy rather than share: the two projections are independent values.
		duplicate := resets
		used.Reset = &resets
		remaining.Reset = &duplicate
	}

	// Decide on the projected percentages, not the source pointers: an upstream
	// window object with no percentage would otherwise emit an empty row that
	// claims success without carrying any quota data.
	if used.FiveH == nil && used.Weekly == nil && used.Monthly == nil {
		return Window{}, Window{}, false
	}
	return used, remaining, true
}

// windowFor picks the first populated key, falling back to the legacy
// primary/secondary fields some providers still set.
func windowFor(group provider.Group, keys []string, fallback *provider.Window) *provider.Window {
	for _, key := range keys {
		if window, found := group.Windows[key]; found && window != nil {
			return window
		}
	}
	return fallback
}

// split derives both percentages from one window, so used and remaining can
// never disagree.
func split(window *provider.Window) (used, remaining *int) {
	rest, ok := provider.Percentage(window)
	if !ok {
		return nil, nil
	}
	usedValue := 100 - rest
	remainingValue := rest
	return &usedValue, &remainingValue
}
