package api

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/events"
	"github.com/Kavinraja-G/DailyRill/internal/store"
	"github.com/Kavinraja-G/DailyRill/internal/userdata"
)

const (
	maxDataFile = 2 << 30
	// stall is how long a transfer of any size may stand still.
	stall = time.Minute
)

func (s *server) exportData(w http.ResponseWriter, r *http.Request, u store.User) error {
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="dailyrill-export-`+time.Now().Format(time.DateOnly)+`.zip"`)
	ctl := http.NewResponseController(w)
	out := bufio.NewWriterSize(writerFunc(func(p []byte) (int, error) {
		ctl.SetWriteDeadline(time.Now().Add(stall))
		return w.Write(p)
	}), 64<<10)
	err := s.Store.ExportUserData(r.Context(), u.ID, out, s.Version)
	if err == nil {
		err = out.Flush()
	}
	if err != nil {
		if r.Context().Err() == nil {
			s.Log.Error("could not write an export", "user", u.ID, "error", err)
		}
		panic(http.ErrAbortHandler) // the only way to tell the browser that the file is not complete
	}
	return nil
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// importData keeps the upload on disk while it works on it. It answers with a line
// of JSON whenever there is progress, so that nobody on the way gives up waiting.
func (s *server) importData(w http.ResponseWriter, r *http.Request, u store.User) error {
	ctl := http.NewResponseController(w)
	ctl.SetReadDeadline(time.Time{})
	ctl.SetWriteDeadline(time.Time{})
	release, err := takeSlot(r, s.imports)
	if err != nil {
		return err
	}
	defer release()

	dir := "" // the system's own place for such files
	if !s.Store.OnPostgres() {
		dir = s.Config.DataDir // it has room, while /tmp may be in memory
	}
	tmp, err := os.CreateTemp(dir, "import-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	os.Remove(tmp.Name()) // at once where that works, so that a crash leaves nothing behind

	body := http.MaxBytesReader(w, r.Body, maxDataFile)
	size, err := io.Copy(tmp, readerFunc(func(p []byte) (int, error) {
		ctl.SetReadDeadline(time.Now().Add(stall))
		return body.Read(p)
	}))
	ctl.SetReadDeadline(time.Time{})
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		return &apiError{http.StatusRequestEntityTooLarge, "too_large", "The file is larger than 2 GB. Whoever runs this server can import it with `dailyrill import`."}
	} else if err != nil {
		return err
	}
	file, err := userdata.Open(tmp, size)
	if err != nil {
		return err
	}

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("X-Accel-Buffering", "no") // nginx would hold the lines back
	say := func(what string, v any) {
		ctl.SetWriteDeadline(time.Now().Add(stall))
		json.NewEncoder(w).Encode(map[string]any{what: v}) // if the client left, the context ends
		ctl.Flush()
	}
	say("percent", 0)
	added, err := s.Store.ImportUserData(r.Context(), u.ID, file, func(percent int) { say("percent", percent) })
	// Even a part of it is something new to look at.
	s.Scheduler.Wake()
	s.Bus.Publish(events.Event{Name: events.FeedUpdated, UserID: u.ID, Data: events.FeedUpdate{}})
	if err != nil {
		if e := s.explain(r, err); e != nil {
			say("error", e)
		}
		return nil
	}
	say("done", added)
	return nil
}
