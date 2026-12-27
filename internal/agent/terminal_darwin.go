package agent

func unprivilegedShell(start func() error) error { return start() }
