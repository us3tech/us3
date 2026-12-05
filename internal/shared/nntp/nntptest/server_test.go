package nntptest

import (
	"strings"
	"testing"
	"time"
)

func article(id string) string {
	return "From: probe@example.invalid\r\nNewsgroups: alt.test\r\nSubject: x\r\nMessage-ID: " + id + "\r\n\r\n.starts with a dot\r\nbody"
}

func TestAPostedArticleCanBeFetched(t *testing.T) {
	s, err := Start()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c, err := s.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Post(article("<a@test>")); err != nil {
		t.Fatal(err)
	}
	if !s.Has("<a@test>") || s.Posted() != 1 {
		t.Fatalf("has %v, posted %d", s.Has("<a@test>"), s.Posted())
	}
	_, body, err := c.Article("<a@test>")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(body, "\n"), ".starts with a dot") {
		t.Errorf("the dot-stuffed line came back as %q", body)
	}
}

func TestPostsWaitPastTheHold(t *testing.T) {
	s, _ := Start()
	defer s.Close()
	s.HoldPostsAfter(1)
	c, _ := s.Dial()
	defer c.Close()
	if _, err := c.Post(article("<1@test>")); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := c.Post(article("<2@test>")); done <- err }()
	select {
	case <-done:
		t.Fatal("the second post was answered while held")
	case <-time.After(100 * time.Millisecond):
	}
	s.ReleasePosts()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestRemoveForgetsAGhost(t *testing.T) {
	s, _ := Start()
	defer s.Close()
	s.Ghost("<g@test>")
	s.Remove("<g@test>")
	c, err := s.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ok, _, err := c.Stat("<g@test>")
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Error("STAT still answers 223 for a removed ghost")
	}
}
