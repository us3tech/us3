package handler

import (
	"os"
	"path/filepath"

	"github.com/us3tech/us3/internal/shared/desktop"
)

func NativeStartMenu() (Switch, error) {
	path := filepath.Join(os.Getenv("APPDATA"), "Microsoft", "Windows", "Start Menu", "Programs", "turbine.lnk")
	return startMenuSwitch{run: desktop.Run, path: path}, nil
}
