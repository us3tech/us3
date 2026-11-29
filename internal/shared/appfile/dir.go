package appfile

import (
	"os"
	"path/filepath"
)

// Dir is where both tools keep their files. os.UserConfigDir resolves it
// per system: $XDG_CONFIG_HOME or ~/.config, ~/Library/Application
// Support, %AppData%. US3_CONFIG_DIR overrides it outright: a bundle
// started by LaunchServices cannot be given another HOME — macOS keeps
// its own — but LSEnvironment does pass other variables through
// (docs/spike-systray.md), so tests against a real bundle isolate the
// files this way instead.
func Dir() (string, error) {
	if dir := os.Getenv("US3_CONFIG_DIR"); dir != "" {
		return dir, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "us3"), nil
}
