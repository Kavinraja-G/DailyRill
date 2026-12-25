// Command bench measures a built dailyrill binary. See README.md.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"runtime"
	"slices"
	"time"
)

const (
	folderFeeds = 100 // feeds in the folder that is listed
	perFeed     = 30  // items served by each local feed
)

var (
	binary   = flag.String("bin", "bin/dailyrill", "the dailyrill binary to measure")
	articles = flag.Int("articles", 1_000_000, "articles in the database for the latency runs")
	feeds    = flag.Int("feeds", 500, "local feeds to subscribe to")
	samples  = flag.Int("samples", 50, "requests per latency measurement")
	settle   = flag.Duration("settle", time.Minute, "wait after the first fetch before reading idle memory")
	postgres = flag.String("postgres", "", "measure on this empty Postgres database instead of SQLite")
	keep     = flag.Bool("keep", false, "keep the data folder")
)

func main() {
	flag.Parse()
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "bench:", err)
		os.Exit(1)
	}
}

func run() error {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		return errors.New("memory can only be measured on Linux and macOS")
	}
	if *feeds < folderFeeds || *samples < 1 {
		return fmt.Errorf("need -feeds >= %d and -samples >= 1", folderFeeds)
	}
	// The searches need seeded articles on top of the fetched ones.
	if least := *feeds*perFeed + 1000; *articles < least {
		return fmt.Errorf("need -articles >= %d", least)
	}
	if _, err := os.Stat(*binary); err != nil {
		return fmt.Errorf("%w (run `make bin` first)", err)
	}
	if *postgres != "" {
		if err := checkEmpty(); err != nil {
			return err
		}
	}
	dir, err := os.MkdirTemp("", "dailyrill-bench-")
	if err != nil {
		return err
	}
	if *keep {
		fmt.Println("Data folder:", dir)
	} else {
		defer os.RemoveAll(dir)
	}

	source, err := serveFeeds(*feeds)
	if err != nil {
		return err
	}
	defer source.close()

	// First run: subscribe and fetch everything.
	srv, err := start(*binary, dir)
	if err != nil {
		return err
	}
	defer srv.stop()
	if err := srv.setup(); err != nil {
		return err
	}
	time.Sleep(5 * time.Second)
	empty, _, err := srv.memory()
	if err != nil {
		return err
	}

	progress("fetching %d feeds (%s)", *feeds, source.hosts)
	began := time.Now()
	if err := srv.importFeeds(source.urls); err != nil {
		return err
	}
	fetched, failed, err := waitFetched(dir, *feeds)
	if err != nil {
		return err
	}
	took := time.Since(began)
	_, refreshPeak, err := srv.memory()
	if err != nil {
		return err
	}
	progress("waiting %s for memory to settle", *settle)
	time.Sleep(*settle)
	settled, _, err := srv.memory()
	if err != nil {
		return err
	}
	if err := srv.stop(); err != nil {
		return err
	}

	// Second run: the same server over a large database.
	progress("seeding up to %d articles", *articles)
	total, unread, err := seed(dir, *articles)
	if err != nil {
		return err
	}
	if err := suppressBackup(dir); err != nil {
		return err
	}
	restarted, err := start(*binary, dir)
	if err != nil {
		return err
	}
	defer restarted.stop()
	restarted.cookies(srv)
	time.Sleep(5 * time.Second)
	largeIdle, _, err := restarted.memory()
	if err != nil {
		return err
	}
	progress("measuring queries")
	rows, err := latencies(restarted, dir, *samples)
	if err != nil {
		return err
	}
	largeAfter, largePeak, err := restarted.memory()
	if err != nil {
		return err
	}

	fmt.Printf("\n%s/%s, %d CPUs, %s\n", runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), runtime.Version())
	fmt.Printf("%d feeds x %d items on %s; %d fetched, %d failed\n", *feeds, perFeed, source.hosts, fetched, failed)
	fmt.Printf("latency database: %s, %d articles, %d unread\n", map[bool]string{true: "Postgres", false: "SQLite"}[*postgres != ""], total, unread)
	fmt.Printf("memory: %s\n\n", memorySource)
	line := func(name, value, target string, miss bool) {
		verdict := ""
		switch {
		case name == "MEASUREMENT", target == "":
		case miss:
			verdict = "MISSED"
		default:
			verdict = "ok"
		}
		fmt.Printf("%-40s %-26s %-10s %s\n", name, value, target, verdict)
	}
	memory := func(name string, bytes int64, targetMiB int64) {
		target := ""
		if targetMiB > 0 {
			target = fmt.Sprintf("< %d MiB", targetMiB)
		}
		line(name, fmt.Sprintf("%.1f MiB", float64(bytes)/(1<<20)), target, bytes >= targetMiB<<20)
	}
	line("MEASUREMENT", "RESULT", "TARGET", false)
	line("first fetch of all feeds", took.Round(10*time.Millisecond).String(), "", false)
	memory("memory: idle, no feeds", empty, 30)
	memory("memory: peak during first fetch", refreshPeak, 80)
	memory("memory: idle, settled after fetch", settled, 30)
	memory("memory: idle, large database, restarted", largeIdle, 30)
	memory("memory: after queries, large database", largeAfter, 0)
	memory("memory: peak during queries", largePeak, 0)
	for _, r := range rows {
		slices.Sort(r.times)
		p50, p95 := percentile(r.times, 50), percentile(r.times, 95)
		target := ""
		if r.list {
			target = "p95 < 50ms"
		}
		line(r.name, fmt.Sprintf("p50 %s  p95 %s", ms(p50), ms(p95)), target, p95 >= 50*time.Millisecond)
	}
	return nil
}

func progress(format string, args ...any) { fmt.Fprintf(os.Stderr, "bench: "+format+"\n", args...) }

// percentile uses the nearest rank of sorted times.
func percentile(sorted []time.Duration, p int) time.Duration {
	return sorted[(len(sorted)*p+99)/100-1]
}

func ms(d time.Duration) string { return fmt.Sprintf("%.1fms", float64(d.Microseconds())/1000) }
