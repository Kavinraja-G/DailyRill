package main

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"time"
)

type row struct {
	name  string
	list  bool // has the list target
	times []time.Duration
}

func latencies(s *server, dir string, n int) ([]row, error) {
	db, err := open(dir)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	var maxID, folderID, firstFeed, feedCount int64
	if err := db.QueryRow("SELECT (SELECT max(id) FROM articles), (SELECT id FROM folders), (SELECT min(id) FROM feeds), (SELECT count(*) FROM feeds)").
		Scan(&maxID, &folderID, &firstFeed, &feedCount); err != nil {
		return nil, err
	}

	var rows []row
	// timed runs call count times; the response must satisfy check.
	timed := func(name string, list bool, count int, before func() error, call func(i int) ([]byte, error)) error {
		r := row{name: name, list: list}
		for i := range count {
			if before != nil {
				if err := before(); err != nil {
					return err
				}
			}
			began := time.Now()
			out, err := call(i)
			r.times = append(r.times, time.Since(began))
			if err != nil {
				return err
			}
			var got struct {
				Articles, Feeds []json.RawMessage
				Marked          *int
			}
			if err := json.Unmarshal(out, &got); err != nil {
				return err
			}
			// An empty answer would make a meaningless timing.
			if len(got.Articles) == 0 && len(got.Feeds) == 0 && (got.Marked == nil || *got.Marked == 0) {
				return fmt.Errorf("%s: the answer was empty", name)
			}
		}
		rows = append(rows, r)
		return nil
	}
	get := func(path func() string) func(int) ([]byte, error) {
		return func(int) ([]byte, error) { return s.do("GET", "/api/v1"+path(), "", nil) }
	}
	fixed := func(path string) func(int) ([]byte, error) { return get(func() string { return path }) }
	mark := func(body string) ([]byte, error) {
		return s.do("POST", "/api/v1/articles/mark-read", "application/json", []byte(body))
	}

	for _, q := range []struct {
		name string
		list bool
		call func(int) ([]byte, error)
	}{
		{"article list", true, fixed("/articles")},
		{"unread list", true, fixed("/articles?unread=true")},
		{"one feed", true, get(func() string { return fmt.Sprintf("/articles?feed_id=%d", firstFeed+rand.Int64N(feedCount)) })},
		{fmt.Sprintf("folder of %d feeds", folderFeeds), true, fixed(fmt.Sprintf("/articles?folder_id=%d", folderID))},
		{"search, common word", false, fixed("/articles?q=" + commonWord)},
		{"search, rare word", false, fixed("/articles?q=" + rareWord)},
		{"search, several words", false, fixed("/articles?q=" + commonWord + "+" + vocabulary[0] + "+" + vocabulary[1])},
		{"GET /feeds (unread counts)", false, fixed("/feeds")},
	} {
		if _, err := q.call(0); err != nil { // warm up
			return nil, err
		}
		if err := timed(q.name, q.list, n, nil, q.call); err != nil {
			return nil, err
		}
	}

	// A different feed each time, so that each has something to mark.
	err = timed("mark all read, one feed", false, min(n, int(feedCount)), nil, func(i int) ([]byte, error) {
		return mark(fmt.Sprintf(`{"max_id":%d,"feed_id":%d}`, maxID, firstFeed+int64(i)))
	})
	if err != nil {
		return nil, err
	}
	// Slow to repeat, so fewer samples: p95 is the worst of them.
	reset := func() error {
		_, err := db.Exec("UPDATE articles SET is_read = 0 WHERE content_hash % 5 = 0")
		if err == nil {
			err = tidy(db)
		}
		return err
	}
	everything := min(n, 5)
	err = timed(fmt.Sprintf("mark everything read (%d runs)", everything), false, everything, reset, func(int) ([]byte, error) {
		return mark(fmt.Sprintf(`{"max_id":%d}`, maxID))
	})
	return rows, err
}
