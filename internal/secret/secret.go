// Package secret carries credential values without letting them reach logs or
// formatted output by accident. It performs no I/O and no resolution; callers
// own the raw value explicitly through Raw.
package secret

import (
	"fmt"
	"log/slog"
)

// Secret is one credential value. Every representation except Raw is masked.
type Secret string

// Raw returns the credential. The explicit name keeps accidental formatting
// from leaking the value.
func (s Secret) Raw() string { return string(s) }

// IsEmpty reports whether the secret carries no value.
func (s Secret) IsEmpty() bool { return s == "" }

// String returns the masked rendering, so %v and %s are safe by default.
func (s Secret) String() string { return Mask(string(s)) }

// GoString masks the value even under %#v formatting.
func (s Secret) GoString() string { return fmt.Sprintf("secret.Secret(%q)", s.String()) }

// LogValue keeps structured loggers on the masked rendering.
func (s Secret) LogValue() slog.Value { return slog.StringValue(s.String()) }

// MarshalText keeps encoding/json on the masked rendering.
func (s Secret) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

// Mask returns a length-adaptive fixed rendering of raw. It never leaks the
// exact length beyond a coarse bucket and never echoes control bytes.
func Mask(raw string) string {
	runes := []rune(raw)
	for _, r := range runes {
		if r < 0x20 || r == 0x7f {
			return "****"
		}
	}
	switch n := len(runes); {
	case n == 0:
		return ""
	case n <= 8:
		return "****"
	case n <= 16:
		return string(runes[:2]) + "****" + string(runes[n-2:])
	default:
		return string(runes[:4]) + "****" + string(runes[n-4:])
	}
}
