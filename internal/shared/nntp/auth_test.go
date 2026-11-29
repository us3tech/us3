package nntp_test

import (
	"errors"
	"testing"

	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/shared/nntp/nntptest"
)

func TestRejectedAuthCarriesTheCode(t *testing.T) {
	srv, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	srv.RejectAuth(481, "Authentication failed")

	c, err := srv.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	err = c.Auth("someone", "wrong")
	var ne *nntp.Error
	if !errors.As(err, &ne) || ne.Code != 481 || ne.Op != "AUTHINFO PASS" {
		t.Fatalf("err = %#v, want *Error with 481 on AUTHINFO PASS", err)
	}
}

func TestARefusingGreetingCarriesTheCode(t *testing.T) {
	srv, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	srv.Greet(502, "Too many connections")

	_, err = srv.Dial()
	var ne *nntp.Error
	if !errors.As(err, &ne) || ne.Code != 502 || ne.Op != "GREETING" {
		t.Fatalf("err = %#v, want *Error with 502 on GREETING", err)
	}
}
