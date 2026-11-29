package handler

import (
	"os"
	"path/filepath"
)

func Native() (System, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		dataHome = filepath.Join(home, ".local", "share")
	}
	dirs := os.Getenv("XDG_DATA_DIRS")
	if dirs == "" {
		dirs = "/usr/local/share:/usr/share"
	}
	return xdg{run: execRun, start: execStart, dataHome: dataHome, dataDirs: filepath.SplitList(dirs)}, nil
}
