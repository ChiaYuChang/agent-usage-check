// Package pathx validates filesystem paths and executable settings taken from
// configuration. Every check here is pure: no filesystem access happens.
package pathx

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// ValidateAbs checks a path that must name an exact location: absolute, free of
// "." and ".." segments, and without a trailing or doubled separator.
//
// The segment walk runs on the raw string on purpose. filepath.Clean and
// filepath.Join silently collapse "..", so a check performed after either of
// them would happily accept /etc/../shadow.
func ValidateAbs(p string) error {
	if p == "" {
		return errors.New("path is empty")
	}
	if err := validateText(p); err != nil {
		return err
	}
	if !filepath.IsAbs(p) {
		return fmt.Errorf("path %q must be absolute", p)
	}
	if strings.HasSuffix(p, "/") {
		return fmt.Errorf("path %q must not end with a slash", p)
	}

	segments := strings.Split(p, "/")
	for i, seg := range segments {
		if i == 0 {
			// The leading empty segment of an absolute path.
			continue
		}
		switch seg {
		case "":
			return fmt.Errorf("path %q contains an empty segment", p)
		case ".":
			return fmt.Errorf(`path %q contains a "." segment`, p)
		case "..":
			return fmt.Errorf(`path %q contains a ".." segment`, p)
		}
	}
	return nil
}

// ValidateExec checks an executable setting. A value containing "/" is treated
// as a path and must therefore be absolute; anything else is a bare command
// name resolved through PATH.
func ValidateExec(s string) error {
	if s == "" {
		return errors.New("exec is empty")
	}
	if err := validateText(s); err != nil {
		return err
	}
	if strings.Contains(s, "/") {
		return ValidateAbs(s)
	}
	switch s {
	case ".", "..":
		return fmt.Errorf("exec %q is not a command name", s)
	}
	return nil
}

func validateText(s string) error {
	if strings.TrimSpace(s) != s {
		return fmt.Errorf("%q has leading or trailing whitespace", s)
	}
	if strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return fmt.Errorf("%q contains control characters", s)
	}
	return nil
}
