package handler

func Native() (System, error) {
	return win{run: execRun, start: execStart}, nil
}
