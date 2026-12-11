package xdg

import (
	"path/filepath"
	"testing"
)

func TestConfigHome(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	xdgDir := filepath.Join(t.TempDir(), "xdg")

	tests := []struct {
		name    string
		xdg     string
		setXDG  bool
		home    string
		want    string
		wantErr bool
	}{
		{name: "xdg wins", xdg: xdgDir, setXDG: true, home: home, want: xdgDir},
		{name: "fallback to home", setXDG: true, home: home, want: filepath.Join(home, ".config")},
		{name: "blank xdg ignored", xdg: "   ", setXDG: true, home: home, want: filepath.Join(home, ".config")},
		{name: "xdg cleaned", xdg: xdgDir + "//x/../", setXDG: true, home: home, want: xdgDir},
		{name: "relative xdg rejected", xdg: "rel/path", setXDG: true, home: home, wantErr: true},
		{name: "no xdg no home", setXDG: true, home: "", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", tc.home)
			if tc.setXDG {
				t.Setenv("XDG_CONFIG_HOME", tc.xdg)
			}

			got, err := ConfigHome()
			if (err != nil) != tc.wantErr {
				t.Fatalf("ConfigHome() error = %v, wantErr %v", err, tc.wantErr)
			}
			if err == nil && got != tc.want {
				t.Errorf("ConfigHome() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestConfigFile(t *testing.T) {
	xdgDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdgDir)

	got, err := ConfigFile()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(xdgDir, AppDir, "config.yaml")
	if got != want {
		t.Errorf("ConfigFile() = %q, want %q", got, want)
	}
}
