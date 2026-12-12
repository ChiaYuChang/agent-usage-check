package formatter

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"agent-usage-check/internal/provider"
)

// ErrReported signals that a failure reason has already been written to the
// error writer. Callers must exit non-zero without printing it again.
var ErrReported = errors.New("failure already reported")

// Format selects how a status is rendered.
type Format string

const (
	// FormatJSON emits the structured document built by NewJSON.
	FormatJSON Format = "json"
	// FormatSimple emits the {"text","alt"} pair a bar can consume directly. The
	// name describes the shape, not one particular bar.
	FormatSimple Format = "simple"
	// FormatText emits one fixed-width line and nothing else.
	FormatText Format = "text"
	// FormatHuman emits the multi-line report: progress bars, reset countdowns and
	// reload tokens. It is human-facing and has no machine-readable form.
	FormatHuman Format = "human"
)

// DefaultTextFormat renders the status bar text at a fixed width: icon in 2
// cells, each value in 4 cells (numbers via %3d%%, missing as "N/A ").
// It takes (icon, 5hr-value, 1w-value), all pre-rendered strings.
const DefaultTextFormat = "%2s  5hr: %s 1w: %s"

// DefaultTimeLayout is used when none is configured.
const DefaultTimeLayout = "2006-01-02 15:04"

// DisplayOptions carries every rendering knob. It is deliberately flat so the
// formatter needs no knowledge of the configuration schema.
type DisplayOptions struct {
	Format Format
	Mode   string
	// Reset selects how a reset moment is rendered: "relative" for a countdown,
	// "absolute" for a timestamp.
	Reset         string
	Icon          string
	RemainingChar string
	UsedChar      string
	TextFormat    string
	TimeLayout    string
}

func (o DisplayOptions) textFormat() string {
	if o.TextFormat == "" {
		return DefaultTextFormat
	}
	return o.TextFormat
}

func (o DisplayOptions) timeLayout() string {
	if o.TimeLayout == "" {
		return DefaultTimeLayout
	}
	return o.TimeLayout
}

// textValue renders a percentage as a fixed 4-cell field.
func textValue(ok bool, v int) string {
	if !ok {
		return "N/A "
	}
	return fmt.Sprintf("%3d%%", v)
}

// SimpleOutput is the {"text","alt"} pair consumed by status bars.
type SimpleOutput struct {
	Text string `json:"text"`
	Alt  string `json:"alt"`
}

// WindowDetails renders one window for the detail report.
func WindowDetails(label string, value *provider.Window, options DisplayOptions) string {
	remaining, ok := provider.Percentage(value)
	if !ok {
		return fmt.Sprintf("%s: %s\n[%s]", label, provider.NotApplicable,
			provider.Bar(value, 28, options.RemainingChar, options.UsedChar))
	}

	used := 100 - remaining
	details := fmt.Sprintf("%s: %d%% remaining, %d%% used\n[%s]", label, remaining, used,
		provider.Bar(value, 28, options.RemainingChar, options.UsedChar))
	if line := resetLine(value, options); line != "" {
		details += "\n" + line
	}
	return details
}

// resetLine renders the reset of one window, as a countdown or as a local
// timestamp depending on display.reset.
func resetLine(value *provider.Window, options DisplayOptions) string {
	if !windowResetUsable(value) {
		// An unused window has not started its timer, so it has no reset to report.
		return ""
	}
	if options.Reset == ResetAbsolute {
		if value.ResetTime == nil || value.ResetTime.IsZero() {
			return ""
		}
		return "Reset at: " + value.ResetTime.Local().Format(options.timeLayout())
	}
	if value.ResetAfter == nil || *value.ResetAfter <= 0 {
		// Already elapsed: a countdown would read "less than 1m", which is a lie.
		// Absolute mode still shows the timestamp; only the countdown is dropped.
		return ""
	}
	return "Reset in: " + provider.DurationString(*value.ResetAfter)
}

// Report renders the detailed multi-line report.
func Report(st *provider.UsageStatus, now time.Time, options DisplayOptions) string {
	if st == nil {
		return "No usage data available.\n"
	}

	queryTime := now
	if queryTime.IsZero() {
		queryTime = time.Now()
	}
	timeStr := queryTime.Format(options.timeLayout())

	var output strings.Builder
	switch st.Provider {
	case "opencode-go":
		output.WriteString("OpenCode Go Usage\n")
		fmt.Fprintf(&output, "Query time: %s\n\n", timeStr)

		group := provider.Group{Primary: st.Primary, Secondary: st.Secondary, Windows: map[string]*provider.Window{}}
		if len(st.Groups) > 0 {
			group = st.Groups[0]
		}
		if w, ok := group.Windows["rolling"]; ok {
			output.WriteString(WindowDetails("5h", w, options))
			output.WriteString("\n\n")
		} else if group.Primary != nil {
			output.WriteString(WindowDetails("5h", group.Primary, options))
			output.WriteString("\n\n")
		}
		if w, ok := group.Windows["weekly"]; ok {
			output.WriteString(WindowDetails("1w", w, options))
			output.WriteString("\n\n")
		} else if group.Secondary != nil {
			output.WriteString(WindowDetails("1w", group.Secondary, options))
			output.WriteString("\n\n")
		}
		if w, ok := group.Windows["monthly"]; ok {
			output.WriteString(WindowDetails("1m", w, options))
			output.WriteString("\n")
		} else if w, ok := group.Windows["1m"]; ok {
			output.WriteString(WindowDetails("1m", w, options))
			output.WriteString("\n")
		}
		return output.String()

	case "agy":
		output.WriteString("Antigravity (AGY) Usage\n")
		fmt.Fprintf(&output, "Query time: %s\n\n", timeStr)
		for i, group := range st.Groups {
			if i > 0 {
				output.WriteString("\n----------------------------------------\n\n")
			}
			fmt.Fprintf(&output, "[%s]\n", group.Name)
			if group.Description != "" {
				fmt.Fprintf(&output, "%s\n\n", group.Description)
			}

			if w, ok := group.Windows["5h"]; ok {
				output.WriteString(WindowDetails("5h", w, options))
				output.WriteString("\n\n")
			} else if group.Primary != nil {
				output.WriteString(WindowDetails("Primary", group.Primary, options))
				output.WriteString("\n\n")
			}

			if w, ok := group.Windows["1w"]; ok {
				output.WriteString(WindowDetails("1w", w, options))
				output.WriteString("\n")
			} else if group.Secondary != nil {
				output.WriteString(WindowDetails("Secondary", group.Secondary, options))
				output.WriteString("\n")
			}
		}
		return output.String()
	}

	// Default OpenAI / Codex layout.
	output.WriteString("Codex usage\n")
	fmt.Fprintf(&output, "Query time: %s\n\n", timeStr)
	output.WriteString(WindowDetails("5h", st.Primary, options))
	output.WriteString("\n\n")
	output.WriteString(WindowDetails("1w", st.Secondary, options))

	// Credits are nil when the endpoint could not be read, and an empty non-nil
	// slice when it was read and reported nothing. Collapsing the two would claim
	// "None available" for an outage.
	if st.Credits == nil {
		return output.String()
	}
	output.WriteString("\n\nReload Token\n")

	index := 0
	for _, credit := range st.Credits {
		if credit.Status != "available" {
			continue
		}
		index++
		if credit.ExpiresAt.IsZero() {
			fmt.Fprintf(&output, "- #%03d: Expiry unavailable\n", index)
			continue
		}
		fmt.Fprintf(&output, "- #%03d: Expires in %s\n", index, provider.DurationString(credit.ExpiresAt.Sub(now)))
	}
	if index == 0 {
		output.WriteString("- None available\n")
	}
	return output.String()
}

// SimpleStatus renders the {"text","alt"} pair.
func SimpleStatus(st *provider.UsageStatus, status provider.Status, options DisplayOptions) SimpleOutput {
	output := SimpleOutput{
		Text: fmt.Sprintf(options.textFormat(), options.Icon, textValue(false, 0), textValue(false, 0)),
		Alt:  "error",
	}
	if !status.IsOK() || st == nil {
		return output
	}

	primary, primaryOK := provider.Percentage(st.Primary)
	secondary, secondaryOK := provider.Percentage(st.Secondary)
	primaryNum := primary
	secondaryNum := secondary
	if options.Mode == "used" {
		primaryNum = 100 - primary
		secondaryNum = 100 - secondary
	}

	output.Text = fmt.Sprintf(options.textFormat(), options.Icon,
		textValue(primaryOK, primaryNum), textValue(secondaryOK, secondaryNum))
	if (primaryOK && primary == 0) || (secondaryOK && secondary == 0) {
		output.Alt = "exhausted"
	} else {
		output.Alt = "available"
	}
	return output
}

// Emit writes one status to out and any failure reason to errOut. Every format
// produces valid output on success, so a consumer can parse stdout; on failure the
// machine formats still emit a document while the human report writes nothing,
// because there is no machine-readable form of it.
func Emit(out, errOut io.Writer, providerName string, st *provider.UsageStatus, status provider.Status, options DisplayOptions) error {
	var writeErr error

	switch options.Format {
	case FormatJSON:
		writeErr = json.NewEncoder(out).Encode(NewJSON(providerName, st, status, options))
	case FormatText:
		_, writeErr = fmt.Fprintln(out, SimpleStatus(st, status, options).Text)
	case FormatSimple:
		writeErr = json.NewEncoder(out).Encode(SimpleStatus(st, status, options))
	case FormatHuman:
		if status.IsOK() {
			_, writeErr = io.WriteString(out, Report(st, time.Now(), options))
		}
	default:
		writeErr = fmt.Errorf("formatter: unknown format %q", options.Format)
	}

	if writeErr != nil {
		return writeErr
	}
	if !status.IsOK() {
		fmt.Fprintf(errOut, "agent-usage-check: %s\n", status.Error())
		return ErrReported
	}
	return nil
}
