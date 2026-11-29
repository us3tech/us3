package desktop

func Alert(title, msg string) error { return runDialog(osascriptAlert(title, msg)) }
