package cli

import "testing"

func TestEnvUserNamesUS3AccessFirst(t *testing.T) {
	for _, c := range []struct {
		env        map[string]string
		user, pass string
	}{
		{map[string]string{"US3_ACCESS": "a:1", "NNTP_USER": "c", "NNTP_PASS": "3"}, "a", "1"},
		{map[string]string{"NNTP_USER": "c", "NNTP_PASS": "3"}, "c", "3"},
		{map[string]string{"US3_ACCESS": "a:pa:ss"}, "a", "pa:ss"},
		{map[string]string{}, "", ""},
	} {
		user, pass := EnvUser(func(k string) string { return c.env[k] })
		if user != c.user || pass != c.pass {
			t.Errorf("%v: got %q %q, want %q %q", c.env, user, pass, c.user, c.pass)
		}
	}
}
