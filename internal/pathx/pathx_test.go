package pathx

import "testing"

func TestValidateAbs(t *testing.T) {
	valid := []string{
		"/etc/x",
		"/a",
		"/run/secrets/zen",
		"/home/user/.codex/auth.json",
		"/tmp/with space/key",
	}

	invalid := []string{
		"",
		"   ",
		"rel/x",
		"./x",
		"/etc/../shadow",
		"/etc/./passwd",
		"/etc/",
		"/",
		"/etc//passwd",
		" /etc/x",
		"/etc/x ",
		"/etc/\x00x",
		"/etc/x\n",
		"/etc/\x7fx",
	}

	for _, p := range valid {
		if err := ValidateAbs(p); err != nil {
			t.Errorf("ValidateAbs(%q) = %v, want nil", p, err)
		}
	}
	for _, p := range invalid {
		if err := ValidateAbs(p); err == nil {
			t.Errorf("ValidateAbs(%q) = nil, want error", p)
		}
	}
}

func TestValidateAbsRejectsTraversalBeforeCleaning(t *testing.T) {
	// A check placed after filepath.Clean would accept this path.
	if err := ValidateAbs("/etc/../shadow"); err == nil {
		t.Fatal("traversal path accepted")
	}
}

func TestValidateExec(t *testing.T) {
	valid := []string{
		"agy",
		"/usr/bin/agy",
		"/run/current-system/sw/bin/agy",
		"opencode-go",
	}

	invalid := []string{
		"",
		" agy",
		"agy ",
		"../agy",
		"bin/agy",
		"./agy",
		".",
		"..",
		"agy\x00",
		"/usr/bin/agy/",
	}

	for _, s := range valid {
		if err := ValidateExec(s); err != nil {
			t.Errorf("ValidateExec(%q) = %v, want nil", s, err)
		}
	}
	for _, s := range invalid {
		if err := ValidateExec(s); err == nil {
			t.Errorf("ValidateExec(%q) = nil, want error", s)
		}
	}
}
