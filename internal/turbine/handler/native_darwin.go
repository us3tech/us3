package handler

import (
	"os"
	"path/filepath"

	"github.com/us3tech/us3/internal/shared/i18n"
)

func Native() (System, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	m := mac{
		run:      execRun,
		apps:     filepath.Join(home, "Applications"),
		app:      "turbine.app",
		bundleID: "us3.turbine",
		missing:  i18n.T("turbine is no longer where it was registered. Run turbine register again."),
	}
	// Symlinks resolved: BundleOf looks for the literal ".app/Contents/
	// MacOS/" segment, which a symlink into the bundle would not show.
	exe, _ := os.Executable()
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	if bundle := BundleOf(exe); bundle != "" {
		if appID, err := m.idOf(bundle); err == nil {
			m.bundle, m.appID = bundle, appID
		}
	}
	return m, nil
}
