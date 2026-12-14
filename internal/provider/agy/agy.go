package agy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"strings"
	"time"

	"agent-usage-check/internal/provider"
)

const (
	DefaultBinaryPath = "agy"

	// DefaultArgs is what agy 1.5.22 and later accept. Older versions print the same
	// JSON only through print mode, so providers.agy.args exists to override it.
	DefaultArgs = "usage --json"

	// DefaultTimeout is deliberately long: agy performs its own verification,
	// which can take minutes. It only bounds a hung process, so raising it costs a
	// stalled status bar rather than a wrong answer.
	DefaultTimeout = 2 * time.Minute
)

// Spec declares this provider's fixed identity. It needs no credential: the
// bundled binary carries its own session.
var Spec = provider.Spec{Name: "agy"}

// defaultArgs is DefaultArgs as an argument list.
var defaultArgs = strings.Fields(DefaultArgs)

type bucketData struct {
	ID                string  `json:"id"`
	Name              string  `json:"name"`
	Description       string  `json:"description"`
	Window            string  `json:"window"`
	RemainingFraction float64 `json:"remaining_fraction"`
	ResetTime         string  `json:"reset_time"`
}

type groupData struct {
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Buckets     []bucketData `json:"buckets"`
}

type agyResponse struct {
	Status  string `json:"status"`
	Command struct {
		Name string `json:"name"`
		Data struct {
			Description string      `json:"description"`
			Groups      []groupData `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

type Provider struct {
	BinaryPath  string
	TargetGroup string
	Args        []string
	ExecCommand func(ctx context.Context, name string, args ...string) ([]byte, error)

	timeout time.Duration
}

// argsHint explains the one thing that changes between agy releases. It is part of
// both execution and parsing failures because either can mean the command line is
// from another version.
const argsHint = `agy 1.5.22 and newer take "usage --json"; older versions take "-p /usage -output-format json" (providers.agy.args)`

// execWaitDelay bounds how long we wait for the output pipe after the process has
// been killed. CommandContext kills only the direct child, so a grandchild that
// inherited stdout keeps the pipe open; without this the timeout would not bound
// the wall time at all.
const execWaitDelay = 2 * time.Second

func defaultExecCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = execWaitDelay
	return cmd.Output()
}

// Options configures the provider. Agy needs no credential: the binary carries
// its own session.
type Options struct {
	Exec  string
	Group string
	// Args replaces the subcommand handed to the binary. Empty selects DefaultArgs.
	Args []string
	// Timeout bounds one run. Zero selects DefaultTimeout.
	Timeout time.Duration
}

// New validates its inputs so a half-built provider fails here rather than on
// the first fetch.
func New(opts Options) (*Provider, error) {
	if opts.Exec == "" {
		opts.Exec = DefaultBinaryPath
	}
	if opts.Timeout < 0 {
		return nil, fmt.Errorf("agy: timeout must not be negative, got %s", opts.Timeout)
	}
	if opts.Timeout == 0 {
		opts.Timeout = DefaultTimeout
	}
	args := opts.Args
	if len(args) == 0 {
		args = defaultArgs
	}
	for i, arg := range args {
		if arg == "" {
			return nil, fmt.Errorf("agy: args[%d] is empty", i)
		}
	}
	return &Provider{
		BinaryPath:  opts.Exec,
		TargetGroup: opts.Group,
		Args:        args,
		ExecCommand: defaultExecCommand,
		timeout:     opts.Timeout,
	}, nil
}

func (p *Provider) Name() string {
	return "agy"
}

func parseBucket(b bucketData, now time.Time) *provider.Window {
	rem := int(math.Round(b.RemainingFraction * 100))
	used := 100 - rem
	win := &provider.Window{
		RemainingPercent: &rem,
		UsedPercent:      &used,
	}

	if b.ResetTime != "" {
		var t time.Time
		var err error
		if t, err = time.Parse(time.RFC3339Nano, b.ResetTime); err != nil {
			t, err = time.Parse(time.RFC3339, b.ResetTime)
		}
		// A window that is completely unused has not started its timer, so agy cannot
		// compute a reset for it and writes the Unix epoch instead. The percentage is
		// still meaningful; only the reset time is unknown. Keeping the epoch would
		// put 1970 in the output and, in the detail report, a "less than 1m"
		// countdown that is simply wrong.
		if err == nil && t.Unix() > 0 {
			win.ResetTime = &t
			if t.After(now) {
				dur := t.Sub(now)
				win.ResetAfter = &dur
			} else {
				zero := time.Duration(0)
				win.ResetAfter = &zero
			}
		}
	}
	return win
}

func (p *Provider) FetchUsage(ctx context.Context) (*provider.UsageStatus, error) {
	// New normalises BinaryPath and the timeout, so no second default is needed.
	bin := p.BinaryPath

	execFn := p.ExecCommand
	if execFn == nil {
		execFn = defaultExecCommand
	}

	attempt, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	output, err := execFn(attempt, bin, p.Args...)
	if err != nil {
		switch {
		case errors.Is(ctx.Err(), context.Canceled):
			// The caller gave up (Ctrl+C): not a provider failure.
			return nil, ctx.Err()
		case errors.Is(attempt.Err(), context.DeadlineExceeded):
			return nil, &provider.Status{
				Code: provider.StatusExecFailed,
				Details: fmt.Sprintf(
					"%s did not answer within %s; raise providers.agy.timeout if it needs longer",
					bin, p.timeout),
			}
		}
		return nil, &provider.Status{
			Code: provider.StatusExecFailed,
			Details: fmt.Sprintf("failed to execute %s %s: %v; %s",
				bin, strings.Join(p.Args, " "), err, argsHint),
		}
	}

	var resp agyResponse
	if err := json.Unmarshal(output, &resp); err != nil {
		return nil, &provider.Status{
			Code:    provider.StatusParseFailed,
			Details: "agy did not print the expected JSON; " + argsHint,
		}
	}

	now := time.Now()
	var groups []provider.Group

	for _, g := range resp.Command.Data.Groups {
		group := provider.Group{
			Name:        g.Name,
			Description: g.Description,
			Windows:     make(map[string]*provider.Window),
		}

		for _, b := range g.Buckets {
			w := parseBucket(b, now)
			wKey := strings.ToLower(b.Window)
			if wKey == "weekly" {
				wKey = "1w"
			}
			group.Windows[wKey] = w

			if wKey == "5h" {
				group.Primary = w
			} else if wKey == "1w" || wKey == "weekly" {
				group.Secondary = w
			}
		}
		groups = append(groups, group)
	}

	if len(groups) == 0 {
		return nil, fmt.Errorf("no usage groups found in agy response")
	}

	var selectedGroup *provider.Group
	if p.TargetGroup != "" {
		target := strings.ToLower(p.TargetGroup)
		for i := range groups {
			if strings.Contains(strings.ToLower(groups[i].Name), target) {
				selectedGroup = &groups[i]
				break
			}
		}
	}

	if selectedGroup == nil {
		// Default to first group
		selectedGroup = &groups[0]
	}

	return &provider.UsageStatus{
		Provider:  p.Name(),
		Groups:    groups,
		Primary:   selectedGroup.Primary,
		Secondary: selectedGroup.Secondary,
		Credits:   nil, // agy doesn't have credit reload tokens
	}, nil
}
