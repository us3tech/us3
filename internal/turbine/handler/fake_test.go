package handler

// fakeRun stands in for the system's programs: it records every command
// line and answers through reply.
type fakeRun struct {
	calls [][]string
	reply func(call []string) ([]byte, error)
}

func (f *fakeRun) run(name string, args ...string) ([]byte, error) {
	call := append([]string{name}, args...)
	f.calls = append(f.calls, call)
	if f.reply == nil {
		return nil, nil
	}
	return f.reply(call)
}

func (f *fakeRun) start(name string, args ...string) error {
	_, err := f.run(name, args...)
	return err
}

// fakeSystem is a desktop that does what it is told.
type fakeSystem struct {
	current   string
	own       string
	alsoOwn   string // a second name Own recognises, e.g. an old applet
	claimed   []string
	refuse    bool // Claim succeeds, but the system keeps its handler
	forwarded [][2]string
	released  []string
}

func (s *fakeSystem) Current(string) (string, error) { return s.current, nil }
func (s *fakeSystem) Own(name string) bool {
	return name == s.own || (s.alsoOwn != "" && name == s.alsoOwn)
}
func (s *fakeSystem) Notify(string, string) error { return nil }

func (s *fakeSystem) Release(_, previous string) error {
	s.released = append(s.released, previous)
	s.current = previous
	return nil
}

func (s *fakeSystem) Claim(_ string, command []string) error {
	s.claimed = command
	if !s.refuse {
		s.current = s.own
	}
	return nil
}

func (s *fakeSystem) Forward(previous, link string) error {
	s.forwarded = append(s.forwarded, [2]string{previous, link})
	return nil
}
