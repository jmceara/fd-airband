package main

import (
	"fmt"
	"io"
	"net"
	"sort"

	"git.jonis.com.br/jmaurin/fd-airband/setup"
)

// listenNetwork is "tcp4" unless the address names an IPv6 host explicitly:
// the web interface is reached over IPv4 by default, from any computer of the
// network (":8090" and "0.0.0.0:8090" both mean every IPv4 address).
func listenNetwork(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err == nil {
		if ip := net.ParseIP(host); ip != nil && ip.To4() == nil {
			return "tcp"
		}
		if host == "::" || host == "[::]" {
			return "tcp"
		}
	}
	return "tcp4"
}

// accessURLs are the addresses to open the interface at: this computer first,
// then every IPv4 address of the machine when the server listens on all of them.
func accessURLs(a net.Addr, interfaceIPs func() []string) []string {
	host, port, err := net.SplitHostPort(a.String())
	if err != nil {
		return nil
	}
	ip := net.ParseIP(host)
	if ip != nil && !ip.IsUnspecified() {
		return []string{"http://" + net.JoinHostPort(host, port)}
	}
	urls := []string{"http://localhost:" + port}
	for _, s := range interfaceIPs() {
		urls = append(urls, "http://"+net.JoinHostPort(s, port))
	}
	return urls
}

// localIPv4s lists the usable IPv4 addresses of this computer.
func localIPv4s() []string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []string
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || n.IP.To4() == nil || n.IP.IsLoopback() || n.IP.IsLinkLocalUnicast() {
			continue
		}
		out = append(out, n.IP.String())
	}
	sort.Strings(out)
	return out
}

// printBanner tells the user, in plain words, that the receiver is running and
// where to open it.
func printBanner(w io.Writer, ver, cfgPath string, a net.Addr, authEnabled bool) {
	st := setup.NewStyle(w)
	urls := accessURLs(a, localIPv4s)
	fmt.Fprintln(w)
	fmt.Fprintln(w, st.Green("  [ok] ")+st.Bold("FD Airband "+ver+" is running."))
	fmt.Fprintln(w)
	fmt.Fprintln(w, "  Open it in your web browser:")
	for i, u := range urls {
		note := ""
		switch {
		case i == 0 && len(urls) > 1:
			note = "  " + st.Dim("this computer")
		case i == 1:
			note = "  " + st.Dim("other computers on your network")
		}
		fmt.Fprintln(w, "    "+st.Cyan(u)+note)
	}
	fmt.Fprintln(w)
	if authEnabled {
		fmt.Fprintln(w, "  "+st.Dim("The first visit asks you to create the admin password."))
	} else {
		fmt.Fprintln(w, "  "+st.Yellow("Login is off: anyone who can reach this address can control the receiver."))
	}
	fmt.Fprintln(w, "  "+st.Dim("Configuration: "+cfgPath))
	fmt.Fprintln(w, "  "+st.Dim("Press Ctrl+C to stop."))
	fmt.Fprintln(w)
}
