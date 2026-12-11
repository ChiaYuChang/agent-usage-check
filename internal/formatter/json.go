package formatter

import "agent-usage-check/internal/provider"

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
	// Monthly is the monthly window, used by opencode-go only.
	Monthly *int `json:"monthly,omitempty"`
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
		used, remaining, ok := windowsOf(group)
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
func windowsOf(group provider.Group) (used, remaining Window, ok bool) {
	fiveHour := windowFor(group, []string{"5h"}, group.Primary)
	weekly := windowFor(group, []string{"1w"}, group.Secondary)
	monthly := windowFor(group, []string{"monthly", "1m"}, nil)

	used = Window{Group: group.Name}
	remaining = Window{Group: group.Name}

	used.FiveH, remaining.FiveH = split(fiveHour)
	used.Weekly, remaining.Weekly = split(weekly)
	used.Monthly, remaining.Monthly = split(monthly)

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
