package cli

import "net"

// PageAddress is where a browser on this machine reaches bind; an address
// on every interface is reached at 127.0.0.1.
func PageAddress(bind string) string {
	host, port, err := net.SplitHostPort(bind)
	if err != nil {
		return "http://" + bind + "/"
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/"
}
