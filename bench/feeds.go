package main

import (
	"context"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"strings"
	"time"
)

type source struct {
	urls  []string
	hosts string // how the feeds were told apart, for the report
	close func()
}

// serveFeeds serves n feeds, each on its own host name if the system allows,
// because the server fetches at most two feeds of one host at a time.
func serveFeeds(n int) (*source, error) {
	var listeners []net.Listener
	s := &source{close: func() {
		for _, l := range listeners {
			l.Close()
		}
	}}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
		fmt.Fprint(w, rss(strings.TrimPrefix(r.URL.Path, "/")))
	})
	listen := func(address string) (string, error) {
		l, err := net.Listen("tcp4", address)
		if err != nil {
			return "", err
		}
		listeners = append(listeners, l)
		go http.Serve(l, handler)
		_, port, err := net.SplitHostPort(l.Addr().String())
		return port, err
	}

	// Linux answers on all of 127.0.0.0/8; macOS only on 127.0.0.1, but
	// resolves every name ending in .localhost to it.
	if probe, err := net.Listen("tcp4", "127.0.1.1:0"); err == nil {
		probe.Close()
		for i := range n {
			ip := fmt.Sprintf("127.0.%d.%d", 1+i/250, 1+i%250)
			port, err := listen(ip + ":0")
			if err != nil {
				s.close()
				return nil, err
			}
			s.urls = append(s.urls, fmt.Sprintf("http://%s:%s/%d", ip, port, i))
		}
		s.hosts = "distinct loopback addresses"
		return s, nil
	}
	port, err := listen("127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	name := func(i int) string { return fmt.Sprintf("feed%d.localhost", i) }
	s.hosts = "distinct *.localhost names"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := net.DefaultResolver.LookupHost(ctx, name(0)); err != nil {
		name = func(int) string { return "127.0.0.1" }
		s.hosts = "ONE host (per-host limit dominates the fetch time)"
	}
	for i := range n {
		s.urls = append(s.urls, fmt.Sprintf("http://%s:%s/%d", name(i), port, i))
	}
	return s, nil
}

func rss(id string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `<?xml version="1.0"?><rss version="2.0"><channel><title>Feed %s</title><link>https://example.com/%s</link><description>Local feed</description>`, id, id)
	r := rand.New(rand.NewPCG(uint64(len(id)), hash(id)))
	for i := range perFeed {
		fmt.Fprintf(&b, `<item><guid>%s-%d</guid><link>https://example.com/%s/%d</link><title>%s</title><pubDate>%s</pubDate><description><![CDATA[%s]]></description></item>`,
			id, i, id, i, sentence(r, 8), time.Now().Add(-time.Duration(i)*12*time.Hour).Format(time.RFC1123Z), body(r))
	}
	b.WriteString(`</channel></rss>`)
	return b.String()
}
