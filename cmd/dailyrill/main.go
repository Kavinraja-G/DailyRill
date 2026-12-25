// Command dailyrill is a self-hosted feed reader.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/api"
	"github.com/Kavinraja-G/DailyRill/internal/auth"
	"github.com/Kavinraja-G/DailyRill/internal/config"
	"github.com/Kavinraja-G/DailyRill/internal/events"
	"github.com/Kavinraja-G/DailyRill/internal/feed"
	"github.com/Kavinraja-G/DailyRill/internal/scheduler"
	"github.com/Kavinraja-G/DailyRill/internal/store"
	"github.com/Kavinraja-G/DailyRill/web"
)

var version = "dev" // set by the release build

const usage = `DailyRill, a self-hosted feed reader

Usage:
  dailyrill [serve]                     run the server
  dailyrill reset-password <username>   set a new password and re-enable the account
                                        (add -admin to also make it an admin)
  dailyrill backup                      write a verified backup; safe while the server runs
  dailyrill restore <file>              replace the database with a backup; stop the server first
  dailyrill healthcheck                 exit 0 if the server on this machine answers
  dailyrill version

Settings come from DAILYRILL_* environment variables; see docs/configuration.md.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	args := os.Args[1:]
	if len(args) == 0 {
		args = []string{"serve"}
	}
	if err := run(ctx, args[0], args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "dailyrill:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cmd string, args []string) error {
	switch cmd {
	case "version", "-v", "--version":
		fmt.Println(version)
		return nil
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	switch cmd {
	case "serve":
		return serve(ctx, cfg)
	case "healthcheck":
		return healthcheck(ctx, cfg)
	case "reset-password":
		return resetPassword(ctx, cfg, args)
	case "backup":
		st, err := openStore(ctx, cfg)
		if err != nil {
			return err
		}
		defer st.Close()
		path, err := st.Backup(ctx)
		if err == nil {
			fmt.Println("Backup written and checked:", path)
		}
		return err
	case "restore":
		if cfg.DatabaseURL != "" {
			return store.ErrOwnBackups
		}
		if len(args) != 1 {
			return errors.New("usage: dailyrill restore <file>")
		}
		kept, err := store.Restore(ctx, cfg.DataDir, args[0])
		if err != nil {
			return err
		}
		fmt.Println("Restored", args[0])
		if kept != "" {
			fmt.Println("The previous database was kept as", kept)
		}
		return nil
	}
	return fmt.Errorf("unknown command %q\n\n%s", cmd, usage)
}

func serve(ctx context.Context, cfg *config.Config) error {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if cfg.DatabaseURL == "" {
		unlock, err := store.Lock(cfg.DataDir)
		if err != nil {
			return err
		}
		defer unlock()
		if store.OnNetworkShare(cfg.DataDir) {
			log.Warn("the data folder is on a network share, where SQLite can corrupt data; move it to a local disk", "folder", cfg.DataDir)
		}
	}
	st, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := createConfiguredAdmin(ctx, cfg, st, log); err != nil {
		return err
	}

	bus := events.NewBus()
	fetcher := feed.New(feed.Options{UserAgent: "DailyRill/" + version, AllowPrivate: cfg.AllowPrivate})
	sched := scheduler.New(st, fetcher, bus, log, cfg.Workers)
	var oidc *auth.OIDC
	if cfg.OIDC != nil {
		oidc = auth.NewOIDC(*cfg.OIDC, st)
	}
	// Requests end with this context, so open event streams do not hold up shutdown.
	reqCtx, endRequests := context.WithCancel(context.Background())
	defer endRequests()
	srv := &http.Server{
		Handler: api.New(api.Deps{Config: cfg, Store: st, Scheduler: sched, Fetcher: fetcher, Bus: bus,
			OIDC: oidc, Web: web.App(), Log: log, Version: version}),
		BaseContext:       func(net.Listener) context.Context { return reqCtx },
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      90 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}

	bgCtx, stopBackground := context.WithCancel(ctx)
	var background sync.WaitGroup
	background.Go(func() { st.Lead(bgCtx, log, sched.Run) })
	if st.OnPostgres() {
		background.Go(func() { bus.Connect(bgCtx, st, log) })
	} else {
		background.Go(func() { dailyBackups(bgCtx, st, log) })
	}
	defer background.Wait()
	defer stopBackground()

	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()
	log.Info("DailyRill is running", "address", ln.Addr().String(), "database", databaseName(st), "version", version)
	if has, err := st.HasUsers(ctx); err == nil && !has {
		log.Info("open the address in a browser to create the first account")
	}
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	time.AfterFunc(2*time.Second, endRequests)
	return srv.Shutdown(stopCtx)
}

func openStore(ctx context.Context, cfg *config.Config) (*store.Store, error) {
	if cfg.DatabaseURL != "" {
		return store.OpenPostgres(ctx, cfg.DatabaseURL)
	}
	return store.Open(ctx, cfg.DataDir)
}

func databaseName(st *store.Store) string {
	if st.OnPostgres() {
		return "Postgres"
	}
	return "SQLite"
}

func createConfiguredAdmin(ctx context.Context, cfg *config.Config, st *store.Store, log *slog.Logger) error {
	if cfg.AdminUsername == "" {
		return nil
	}
	if has, err := st.HasUsers(ctx); err != nil || has {
		return err // the settings only matter for an empty database
	}
	if err := auth.ValidatePassword(cfg.AdminPassword); err != nil {
		return fmt.Errorf("DAILYRILL_ADMIN_PASSWORD: %w", err)
	}
	hash, err := auth.HashPassword(ctx, cfg.AdminPassword)
	if err != nil {
		return err
	}
	if _, err := st.CreateFirstAdmin(ctx, cfg.AdminUsername, hash); errors.Is(err, store.ErrConflict) {
		return nil // another copy that started at the same time was faster
	} else if err != nil {
		return err
	}
	log.Info("created the admin account", "username", cfg.AdminUsername)
	return nil
}

// dailyBackups backs up once the newest backup is a day old, also after downtime.
func dailyBackups(ctx context.Context, st *store.Store, log *slog.Logger) {
	const every = 24 * time.Hour
	for {
		wait := every
		list, _, err := st.Backups()
		if err != nil {
			log.Error("could not list backups", "error", err)
		}
		if len(list) > 0 {
			wait = every - time.Since(list[0].CreatedAt)
		} else if has, err := st.HasUsers(ctx); err == nil && has {
			wait = 0
		} else {
			wait = time.Hour // nothing to back up yet
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(max(wait, time.Minute)):
		}
		if has, err := st.HasUsers(ctx); err != nil || !has {
			continue
		}
		if _, err := st.Backup(ctx); err != nil && ctx.Err() == nil {
			log.Error("BACKUP FAILED; trying again in an hour", "error", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Hour):
			}
		}
	}
}

func resetPassword(ctx context.Context, cfg *config.Config, args []string) error {
	fs := flag.NewFlagSet("reset-password", flag.ContinueOnError)
	admin := fs.Bool("admin", false, "also make the account an admin")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: dailyrill reset-password [-admin] <username>")
	}
	st, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	u, err := st.UserByName(ctx, fs.Arg(0))
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("there is no user named %q", fs.Arg(0))
	} else if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "New password for %s (visible as you type): ", u.Username)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return err
	}
	password := strings.TrimRight(line, "\r\n")
	if err := auth.ValidatePassword(password); err != nil {
		return err
	}
	hash, err := auth.HashPassword(ctx, password)
	if err != nil {
		return err
	}
	enabled := false
	up := store.UserUpdate{PasswordHash: &hash, Disabled: &enabled}
	if *admin {
		up.IsAdmin = admin
	}
	if _, err := st.UpdateUser(ctx, u.ID, up); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "Password changed. Every session of this account was logged out.")
	if !cfg.PasswordLogin {
		fmt.Fprintln(os.Stderr, "Password login is off: set DAILYRILL_PASSWORD_LOGIN=true and restart to use it.")
	}
	return nil
}

func healthcheck(ctx context.Context, cfg *config.Config) error {
	host, port, err := net.SplitHostPort(cfg.Listen)
	if err != nil {
		return err
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "localhost"
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+"/healthz", nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("the server answered %s", res.Status)
	}
	return nil
}
