package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/opml"
	"github.com/Kavinraja-G/DailyRill/internal/scheduler"
	"github.com/Kavinraja-G/DailyRill/internal/store"
)

const maxOPML = 5 << 20

func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 200 {
		return "", badRequest("Choose a name of 1 to 200 characters.")
	}
	return name, nil
}

func (s *server) listFolders(w http.ResponseWriter, r *http.Request, u store.User) error {
	list, err := s.Store.Folders(r.Context(), u.ID)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"folders": list})
}

func (s *server) createFolder(w http.ResponseWriter, r *http.Request, u store.User) error {
	var in struct {
		Name     string `json:"name"`
		ParentID *int64 `json:"parent_id"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	name, err := cleanName(in.Name)
	if err != nil {
		return err
	}
	f, err := s.Store.CreateFolder(r.Context(), u.ID, name, in.ParentID)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusCreated, f)
}

func (s *server) updateFolder(w http.ResponseWriter, r *http.Request, u store.User) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Name     *string    `json:"name"`
		ParentID optionalID `json:"parent_id"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.Name != nil {
		if *in.Name, err = cleanName(*in.Name); err != nil {
			return err
		}
	}
	f, err := s.Store.UpdateFolder(r.Context(), u.ID, id, in.Name, in.ParentID.set, in.ParentID.value)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, f)
}

func (s *server) deleteFolder(w http.ResponseWriter, r *http.Request, u store.User) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := s.Store.DeleteFolder(r.Context(), u.ID, id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *server) listFeeds(w http.ResponseWriter, r *http.Request, u store.User) error {
	list, err := s.Store.Feeds(r.Context(), u.ID)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"feeds": list})
}

func (s *server) createFeed(w http.ResponseWriter, r *http.Request, u store.User) error {
	var in struct {
		URL      string `json:"url"`
		Title    string `json:"title"`
		FolderID *int64 `json:"folder_id"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if len(in.URL) > 2048 || len(in.Title) > 300 {
		return badRequest("The address or title is too long.")
	}
	ctx, done, err := s.slowFetch(r)
	if err != nil {
		return err
	}
	defer done()
	f, err := s.Scheduler.Subscribe(ctx, u.ID, in.URL, strings.TrimSpace(in.Title), in.FolderID)
	if errors.Is(err, store.ErrConflict) {
		return &apiError{http.StatusConflict, "already_subscribed", "You already follow this feed."}
	} else if err != nil {
		return err
	}
	return writeJSON(w, http.StatusCreated, f)
}

func (s *server) discoverFeeds(w http.ResponseWriter, r *http.Request, _ store.User) error {
	var in struct {
		URL string `json:"url"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if len(in.URL) > 2048 {
		return badRequest("The address is too long.")
	}
	ctx, done, err := s.slowFetch(r)
	if err != nil {
		return err
	}
	defer done()
	list, err := s.Fetcher.Discover(ctx, in.URL)
	if err != nil {
		return &scheduler.FetchError{Err: err}
	}
	type candidate struct {
		URL   string `json:"url"`
		Title string `json:"title"`
	}
	out := make([]candidate, len(list))
	for i, c := range list {
		out[i] = candidate(c)
	}
	return writeJSON(w, http.StatusOK, map[string]any{"candidates": out})
}

// feedIcon serves a picture that came from another website. The API's content
// policy and nosniff header keep an SVG from running scripts if opened directly.
func (s *server) feedIcon(w http.ResponseWriter, r *http.Request, u store.User) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	icon, version, err := s.Store.FeedIcon(r.Context(), u.ID, id)
	if err != nil {
		return err
	}
	if r.URL.Query().Get("v") == version {
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	}
	w.Header().Set("Content-Type", icon.ContentType)
	w.Write(icon.Data)
	return nil
}

func (s *server) refreshAll(w http.ResponseWriter, r *http.Request, u store.User) error {
	return s.refresh(w, r, u, 0)
}

func (s *server) refreshFeed(w http.ResponseWriter, r *http.Request, u store.User) error {
	id, err := pathID(r)
	if err != nil || id == 0 {
		return store.ErrNotFound
	}
	return s.refresh(w, r, u, id)
}

func (s *server) refresh(w http.ResponseWriter, r *http.Request, u store.User, id int64) error {
	if err := s.Store.QueueFeeds(r.Context(), u.ID, id); err != nil {
		return err
	}
	s.Scheduler.Wake()
	w.WriteHeader(http.StatusAccepted)
	return nil
}

func (s *server) updateFeed(w http.ResponseWriter, r *http.Request, u store.User) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Title    *string    `json:"title"`
		FolderID optionalID `json:"folder_id"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.Title != nil {
		if *in.Title = strings.TrimSpace(*in.Title); len(*in.Title) > 300 {
			return badRequest("The title is too long.")
		}
	}
	f, err := s.Store.UpdateFeed(r.Context(), u.ID, id, in.Title, in.FolderID.set, in.FolderID.value)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, f)
}

func (s *server) deleteFeed(w http.ResponseWriter, r *http.Request, u store.User) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := s.Store.DeleteFeed(r.Context(), u.ID, id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *server) exportOPML(w http.ResponseWriter, r *http.Request, u store.User) error {
	folders, err := s.Store.Folders(r.Context(), u.ID)
	if err != nil {
		return err
	}
	feeds, err := s.Store.Feeds(r.Context(), u.ID)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/x-opml; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="dailyrill-feeds.opml"`)
	return opml.Write(w, "DailyRill feeds", outlines(folders, feeds, 0))
}

// outlines builds the tree below a folder; 0 is the top level.
func outlines(folders []store.Folder, feeds []store.Feed, parent int64) (out []opml.Outline) {
	in := func(id *int64) bool { return (id == nil && parent == 0) || (id != nil && *id == parent) }
	for _, f := range folders {
		if in(f.ParentID) {
			out = append(out, opml.Outline{Title: f.Name, Children: outlines(folders, feeds, f.ID)})
		}
	}
	for _, f := range feeds {
		if in(f.FolderID) {
			out = append(out, opml.Outline{Title: f.Title, FeedURL: f.URL, SiteURL: f.SiteURL})
		}
	}
	return out
}

func (s *server) importOPML(w http.ResponseWriter, r *http.Request, u store.User) error {
	list, err := opml.Parse(http.MaxBytesReader(w, r.Body, maxOPML))
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		return &apiError{http.StatusRequestEntityTooLarge, "too_large", "The file is larger than 5 MB."}
	} else if err != nil {
		return badRequest("This is not a valid OPML file.")
	}
	added, skipped, err := s.Store.ImportOutlines(r.Context(), u.ID, list)
	if err != nil {
		return err
	}
	s.Scheduler.Wake()
	return writeJSON(w, http.StatusOK, map[string]int{"added": added, "skipped": skipped})
}

func (s *server) listArticles(w http.ResponseWriter, r *http.Request, u store.User) error {
	p := params{q: r.URL.Query()}
	q := store.ArticleQuery{
		FeedID: p.id("feed_id"), FolderID: p.id("folder_id"),
		Unread: p.boolean("unread"), Starred: p.boolean("starred"),
		Search: p.q.Get("q"), Oldest: p.q.Get("order") == "oldest",
		Cursor: p.q.Get("cursor"), Limit: p.limit(50, 200),
	}
	if o := p.q.Get("order"); o != "" && o != "newest" && o != "oldest" {
		p.err = badRequest("order must be newest or oldest.")
	}
	if len(q.Search) > 200 {
		p.err = badRequest("The search is too long.")
	}
	if p.err != nil {
		return p.err
	}
	maxID, err := s.Store.MaxArticleID(r.Context())
	if err != nil {
		return err
	}
	list, next, err := s.Store.Articles(r.Context(), u.ID, q)
	if err != nil {
		return err
	}
	out := map[string]any{"articles": list, "next_cursor": nil, "max_id": maxID}
	if next != "" {
		out["next_cursor"] = next
	}
	return writeJSON(w, http.StatusOK, out)
}

type params struct {
	q   url.Values
	err error
}

func (p *params) id(name string) int64 {
	raw := p.q.Get(name)
	if raw == "" {
		return 0
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v < 1 {
		p.err = badRequest(name + " must be a positive number.")
	}
	return v
}

func (p *params) boolean(name string) bool {
	raw := p.q.Get(name)
	if raw == "" {
		return false
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		p.err = badRequest(name + " must be true or false.")
	}
	return v
}

func (p *params) limit(fallback, most int) int {
	if p.q.Get("limit") == "" {
		return fallback
	}
	return int(min(p.id("limit"), int64(most)))
}

func (s *server) getArticle(w http.ResponseWriter, r *http.Request, u store.User) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	a, err := s.Store.Article(r.Context(), u.ID, id)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, a)
}

func (s *server) updateArticle(w http.ResponseWriter, r *http.Request, u store.User) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Read    *bool `json:"read"`
		Starred *bool `json:"starred"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if err := s.Store.UpdateArticle(r.Context(), u.ID, id, in.Read, in.Starred); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *server) markRead(w http.ResponseWriter, r *http.Request, u store.User) error {
	var in struct {
		MaxID    int64 `json:"max_id"`
		FeedID   int64 `json:"feed_id"`
		FolderID int64 `json:"folder_id"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.MaxID < 1 {
		return badRequest("max_id is required.")
	}
	n, changes, err := s.Store.MarkRead(r.Context(), u.ID, in.FeedID, in.FolderID, in.MaxID)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"marked": n, "changes": changes})
}

func (s *server) undoMarkRead(w http.ResponseWriter, r *http.Request, u store.User) error {
	var in struct {
		Changes []int64 `json:"changes"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if len(in.Changes) == 0 || len(in.Changes) > 1000 {
		return badRequest("changes must have 1 to 1000 numbers.")
	}
	if err := s.Store.UndoMarkRead(r.Context(), u.ID, in.Changes); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *server) changes(w http.ResponseWriter, r *http.Request, u store.User) error {
	p := params{q: r.URL.Query()}
	limit := p.limit(500, 1000)
	if p.err != nil {
		return p.err
	}
	c, err := s.Store.Changes(r.Context(), u.ID, p.q.Get("cursor"), limit)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, c)
}

func (s *server) events(w http.ResponseWriter, r *http.Request, u store.User) error {
	ctl := http.NewResponseController(w)
	ctl.SetWriteDeadline(time.Time{})
	events, cancel := s.Bus.Subscribe(u.ID)
	defer cancel()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no") // nginx would hold events back
	io.WriteString(w, ": connected\n\n")
	ctl.Flush()
	beat := time.NewTicker(25 * time.Second)
	defer beat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return nil
		case <-beat.C:
			if _, _, err := s.currentUser(r); err != nil {
				return nil // logged out meanwhile
			}
			io.WriteString(w, ": still here\n\n")
		case e := <-events:
			data, err := json.Marshal(e.Data)
			if err != nil {
				return nil
			}
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.Name, data)
		}
		if ctl.Flush() != nil {
			return nil
		}
	}
}
