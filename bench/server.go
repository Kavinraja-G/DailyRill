package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type server struct {
	cmd     *exec.Cmd
	base    string
	client  *http.Client
	logs    bytes.Buffer
	stopped bool
}

// start runs the binary on a free port and waits until it answers.
func start(binary, dir string) (*server, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	address := l.Addr().String()
	l.Close()

	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	s := &server{cmd: exec.Command(binary, "serve"), base: "http://" + address,
		client: &http.Client{Jar: jar, Timeout: 2 * time.Minute}}
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "DAILYRILL_") {
			s.cmd.Env = append(s.cmd.Env, v)
		}
	}
	s.cmd.Env = append(s.cmd.Env, "DAILYRILL_DATA_DIR="+dir, "DAILYRILL_LISTEN="+address,
		"DAILYRILL_ALLOW_PRIVATE_NETWORKS=127.0.0.0/8", "DAILYRILL_DATABASE_URL="+*postgres)
	s.cmd.Stderr = &s.logs
	if err := s.cmd.Start(); err != nil {
		return nil, err
	}
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, err := s.do("GET", "/healthz", "", nil); err == nil {
			return s, nil
		} else if time.Now().After(deadline) {
			s.stop()
			return nil, fmt.Errorf("the server did not start: %w\n%s", err, s.logs.String())
		}
	}
}

func (s *server) stop() error {
	if s.stopped {
		return nil
	}
	s.stopped = true
	if err := s.cmd.Process.Signal(os.Interrupt); err != nil {
		return err
	}
	kill := time.AfterFunc(20*time.Second, func() { s.cmd.Process.Kill() })
	defer kill.Stop()
	if err := s.cmd.Wait(); err != nil {
		return fmt.Errorf("the server stopped badly: %w\n%s", err, s.logs.String())
	}
	return nil
}

func (s *server) do(method, path, contentType string, body []byte) ([]byte, error) {
	req, err := http.NewRequest(method, s.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	out, err := io.ReadAll(res.Body)
	if err == nil && res.StatusCode >= 300 {
		err = fmt.Errorf("%s %s: %s: %s", method, path, res.Status, out)
	}
	return out, err
}

func (s *server) setup() error {
	body, err := json.Marshal(map[string]string{"username": "bench", "password": "a long bench password"})
	if err != nil {
		return err
	}
	_, err = s.do("POST", "/api/v1/setup", "application/json", body)
	return err
}

// cookies keeps the login of an earlier run; sessions live in the database.
func (s *server) cookies(from *server) {
	old, _ := url.Parse(from.base)
	now, _ := url.Parse(s.base)
	s.client.Jar.SetCookies(now, from.client.Jar.Cookies(old))
}

// importFeeds puts the first folderFeeds feeds in a folder, the rest at the top.
func (s *server) importFeeds(urls []string) error {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0"?><opml version="2.0"><body><outline text="Big">`)
	for i, u := range urls {
		if i == folderFeeds {
			b.WriteString(`</outline>`)
		}
		fmt.Fprintf(&b, `<outline type="rss" text="Feed %d" xmlUrl="%s"/>`, i, u)
	}
	if len(urls) == folderFeeds {
		b.WriteString(`</outline>`)
	}
	b.WriteString(`</body></opml>`)
	_, err := s.do("POST", "/api/v1/opml", "text/x-opml", []byte(b.String()))
	return err
}

var memorySource = map[string]string{
	"linux":  "resident set size from /proc/<pid>/status (VmRSS, peak VmHWM)",
	"darwin": "physical footprint from footprint(1) (phys_footprint, phys_footprint_peak)",
}[runtime.GOOS]

// memory returns the server's current and highest memory use in bytes.
func (s *server) memory() (now, peak int64, err error) {
	pid := strconv.Itoa(s.cmd.Process.Pid)
	var out []byte
	nowKey, peakKey, unit := "VmRSS:", "VmHWM:", int64(1024)
	if runtime.GOOS == "darwin" {
		nowKey, peakKey, unit = "phys_footprint:", "phys_footprint_peak:", 1
		out, err = exec.Command("footprint", "-f", "bytes", pid).Output()
	} else {
		out, err = os.ReadFile("/proc/" + pid + "/status")
	}
	if err != nil {
		return 0, 0, fmt.Errorf("read memory use: %w", err)
	}
	for lines := bufio.NewScanner(bytes.NewReader(out)); lines.Scan(); {
		if f := strings.Fields(lines.Text()); len(f) >= 2 {
			n, _ := strconv.ParseInt(f[1], 10, 64)
			switch f[0] {
			case nowKey:
				now = n * unit
			case peakKey:
				peak = n * unit
			}
		}
	}
	if now == 0 || peak == 0 {
		err = errors.New("no memory figures for the server")
	}
	return now, peak, err
}
