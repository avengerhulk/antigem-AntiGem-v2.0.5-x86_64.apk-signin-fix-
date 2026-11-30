package hub

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"sync"
	"time"
)

// Android x86_64: agy is Google's Linux x64 build (pure Go, static resolver). Android has no /etc/resolv.conf, so
// that resolver falls back to 127.0.0.1:53 / [::1]:53 and every lookup fails ("Can't sign in to Antigravity:
// dial tcp: lookup oauth2.googleapis.com on [::1]:53: connection refused"). Go has no setting for nameservers, but it
// honours HTTPS_PROXY. So the bridge, whose own resolver is already fixed (pkg/androiddns), runs a tiny loopback
// CONNECT proxy and agy's outbound HTTPS (sign-in token exchange, API calls) goes through it: the proxy does the
// DNS lookup and only relays bytes, TLS stays end to end. Loopback addresses are never proxied by Go.

var (
	proxyOnce sync.Once
	proxyAddr string
)

// EnsureConnectProxy starts the loopback CONNECT proxy once and returns its host:port ("" if it could not start).
func EnsureConnectProxy() string {
	proxyOnce.Do(func() {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return
		}
		proxyAddr = ln.Addr().String()
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				go serveConnect(c)
			}
		}()
	})
	return proxyAddr
}

func serveConnect(c net.Conn) {
	defer c.Close()
	_ = c.SetReadDeadline(time.Now().Add(30 * time.Second))
	br := bufio.NewReader(c)
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	if req.Method != http.MethodConnect {
		_, _ = io.WriteString(c, "HTTP/1.1 405 Method Not Allowed\r\nConnection: close\r\n\r\n")
		return
	}
	d := net.Dialer{Timeout: 15 * time.Second}
	up, err := d.Dial("tcp", req.Host) // net.DefaultResolver: androiddns' public/Termux nameservers
	if err != nil {
		_, _ = io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\nConnection: close\r\n\r\n")
		return
	}
	defer up.Close()
	_ = c.SetReadDeadline(time.Time{})
	_, _ = io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n")
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(up, br); done <- struct{}{} }() // br may hold bytes already read after the CONNECT
	go func() { _, _ = io.Copy(c, up); done <- struct{}{} }()
	<-done
}
