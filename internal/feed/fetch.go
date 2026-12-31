// Package feed downloads, parses and sanitises RSS, Atom and JSON feeds.
package feed

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const maxRedirects = 5

type Options struct {
	UserAgent    string
	Timeout      time.Duration // whole request, default 20s
	MaxBytes     int64         // after decompression, default 10 MiB
	AllowPrivate []netip.Prefix
}

type Fetcher struct {
	opts      Options
	transport *http.Transport
	bigFeed   chan struct{} // held while a large feed is parsed
}

func New(o Options) *Fetcher {
	if o.UserAgent == "" {
		o.UserAgent = "DailyRill"
	}
	if o.Timeout <= 0 {
		o.Timeout = 20 * time.Second
	}
	if o.MaxBytes <= 0 {
		o.MaxBytes = 10 << 20
	}
	o.AllowPrivate = slices.Clone(o.AllowPrivate)
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second, Control: dialControl(o.AllowPrivate)}
	return &Fetcher{opts: o, bigFeed: make(chan struct{}, 1), transport: &http.Transport{
		DialContext:         dialer.DialContext,
		ForceAttemptHTTP2:   true,
		DisableCompression:  true, // decompressed here so the size limit covers it
		MaxIdleConns:        50,
		MaxIdleConnsPerHost: 2,
		IdleConnTimeout:     60 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
	}}
}

type Request struct{ URL, ETag, LastModified string }

type Result struct {
	NotModified        bool
	MovedTo            string // set only if every redirect hop was 301 or 308
	ETag, LastModified string
	Feed               *Parsed // nil when NotModified
}

// CleanURL returns the address in the form it is stored and fetched, or
// ErrBadURL if it cannot be one of a feed.
func CleanURL(s string) (string, error) {
	u, err := normalizeURL(s)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

// maxURL is what works everywhere. Postgres refuses to index much longer ones.
const maxURL = 2000

func normalizeURL(s string) (*url.URL, error) {
	s = strings.TrimSpace(s)
	switch {
	case strings.HasPrefix(s, "//"):
		s = "https:" + s
	case !strings.Contains(s, "://"):
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return nil, ErrBadURL
	}
	u.Fragment, u.RawFragment = "", ""
	if len(u.String()) > maxURL {
		return nil, ErrBadURL
	}
	return u, nil
}

type response struct {
	status      int
	header      http.Header
	body        []byte
	cut         bool // the body was longer than allowed, this is its start
	final       *url.URL
	movedTo     string
	contentType string
}

// get performs one request, following redirects. The body is read only on success.
func (f *Fetcher) get(ctx context.Context, u *url.URL, etag, lastModified string) (*response, error) {
	ctx, cancel := context.WithTimeout(ctx, f.opts.Timeout)
	defer cancel()

	permanent, redirected := true, false
	client := &http.Client{
		Transport: f.transport,
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects {
				return errRedirects
			}
			if next.URL.Scheme != "http" && next.URL.Scheme != "https" {
				return ErrBadURL
			}
			redirected = true
			if c := next.Response.StatusCode; c != http.StatusMovedPermanently && c != http.StatusPermanentRedirect {
				permanent = false
			}
			return nil
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, ErrBadURL
	}
	req.Header.Set("User-Agent", f.opts.UserAgent)
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/feed+json, application/xml;q=0.9, text/xml;q=0.9, text/html;q=0.8, */*;q=0.7")
	req.Header.Set("Accept-Encoding", "gzip")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	if lastModified != "" {
		req.Header.Set("If-Modified-Since", lastModified)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, networkError(err)
	}
	defer resp.Body.Close()

	r := &response{status: resp.StatusCode, header: resp.Header, final: resp.Request.URL, contentType: resp.Header.Get("Content-Type")}
	if redirected && permanent {
		moved := *r.final
		// Keep the user's credentials when the site moves within the same host.
		if moved.User == nil && moved.Host == u.Host && (moved.Scheme == u.Scheme || moved.Scheme == "https") {
			moved.User = u.User
		}
		if to := moved.String(); len(to) <= maxURL {
			r.movedTo = to
		}
	}
	if r.status == http.StatusNotModified && (etag != "" || lastModified != "") {
		return r, nil
	}
	if r.status < 200 || r.status > 299 {
		return nil, &StatusError{Code: r.status, RetryAfter: retryAfter(resp.Header.Get("Retry-After"))}
	}
	r.body, r.cut, err = f.readBody(resp)
	if err != nil {
		return nil, err
	}
	return r, nil
}

// readBody reads as much as is allowed, and reports whether there was more.
func (f *Fetcher) readBody(resp *http.Response) (body []byte, cut bool, err error) {
	br := bufio.NewReader(resp.Body)
	var src io.Reader = br
	enc := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Encoding")))
	magic, err := br.Peek(2)
	if err != nil && err != io.EOF {
		return nil, false, networkError(err)
	}
	// Some servers send gzipped files without saying so.
	isGzip := len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b
	switch {
	case isGzip:
		zr, err := gzip.NewReader(br)
		if err != nil {
			return nil, false, &friendly{"the site sent a damaged compressed response", err}
		}
		src = zr
	case enc != "" && enc != "identity" && enc != "gzip" && enc != "x-gzip":
		return nil, false, errors.New("the site used a compression method that is not supported")
	}
	body, err = io.ReadAll(io.LimitReader(src, f.opts.MaxBytes+1))
	if err != nil {
		return nil, false, networkError(err)
	}
	if int64(len(body)) > f.opts.MaxBytes {
		return body[:f.opts.MaxBytes], true, nil
	}
	return body, false, nil
}

const bigFeedBytes = 1 << 20

// parse handles large feeds one at a time: parsing takes several times their
// size in memory, which a small server cannot spare for all workers at once.
func (f *Fetcher) parse(ctx context.Context, r *response) (*Parsed, error) {
	if len(r.body) > bigFeedBytes {
		select {
		case f.bigFeed <- struct{}{}:
			defer func() { <-f.bigFeed }()
		case <-ctx.Done():
			return nil, networkError(ctx.Err())
		}
	}
	if r.cut {
		return parseStart(r.body, r.contentType, r.final)
	}
	return parse(r.body, r.contentType, r.final)
}

func retryAfter(v string) time.Duration {
	if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
		return time.Duration(min(n, 7*24*3600)) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		return max(0, min(time.Until(t), 7*24*time.Hour))
	}
	return 0
}

// Fetch downloads and parses a feed, using a conditional request when
// validators are given.
func (f *Fetcher) Fetch(ctx context.Context, in Request) (*Result, error) {
	u, err := normalizeURL(in.URL)
	if err != nil {
		return nil, err
	}
	r, err := f.get(ctx, u, in.ETag, in.LastModified)
	if err != nil {
		return nil, err
	}
	res := &Result{MovedTo: r.movedTo, ETag: r.header.Get("ETag"), LastModified: r.header.Get("Last-Modified")}
	if r.status == http.StatusNotModified {
		res.NotModified = true
		if res.ETag == "" {
			res.ETag = in.ETag
		}
		if res.LastModified == "" {
			res.LastModified = in.LastModified
		}
		return res, nil
	}
	res.Feed, err = f.parse(ctx, r)
	if err != nil {
		return nil, err
	}
	return res, nil
}
