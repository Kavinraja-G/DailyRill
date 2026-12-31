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
	"path/filepath"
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
  dailyrill reset-password <username>   set a new password and re-enable the account; turns off two-factor login
                                        and disconnects the login provider (add -admin to also make it an admin)
  dailyrill backup                      write a verified backup; safe while the server runs
  dailyrill restore <file>              replace the database with a backup; stop the server first
  dailyrill import <username> <file>    add an export from DailyRill or FreshRSS to an account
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
	case "import":
		return importData(ctx, cfg, args)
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
		store.RemoveUploads(cfg.DataDir, 0)
		if store.OnNetworkShare(cfg.DataDir) {
			log.Warn("the data folder is on a network share, where SQLite can corrupt data; move it to a local disk", "folder", cfg.DataDir)
		}
	} else {
		store.RemoveUploads(os.TempDir(), 24*time.Hour)
	}
	st, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := createConfiguredAdmin(ctx, cfg, st, log); err != nil {
		return err
	}

	key, err := secretKey(ctx, cfg, st, log)
	if err != nil {
		return err
	}
	passkeys, err := auth.NewPasskeys(cfg.BaseURL)
	if err != nil {
		log.Warn("passkeys are off, because they cannot work at this address", "address", cfg.BaseURL.String(), "error", err)
	}

	bus := events.NewBus()
	fetcher := feed.New(feed.Options{UserAgent: "DailyRill/" + version, AllowPrivate: cfg.AllowPrivate})
	sched := scheduler.New(st, fetcher, bus, log, cfg.Workers)
	var oidc *auth.OIDC
	if cfg.OIDC != nil {
		oidc = auth.NewOIDC(*cfg.OIDC, st)
	} else if os.Getenv("DAILYRILL_OIDC_CLIENT_ID") != "" {
		log.Warn("OIDC login is off, because DAILYRILL_OIDC_ISSUER is not set")
	}
	// Requests end with this context, so open event streams do not hold up shutdown.
	reqCtx, endRequests := context.WithCancel(context.Background())
	defer endRequests()
	srv := &http.Server{
		Handler: api.New(api.Deps{Config: cfg, Store: st, Scheduler: sched, Fetcher: fetcher, Bus: bus,
			OIDC: oidc, Key: key, Passkeys: passkeys, Web: web.App(), Log: log, Version: version}),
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
	} else if cfg.BackupEvery > 0 {
		background.Go(func() { scheduledBackups(bgCtx, st, log, cfg.BackupEvery) })
	} else {
		log.Info("scheduled backups are off")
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
	st, err := store.Open(ctx, cfg.DataDir)
	if err == nil {
		st.KeepBackups = cfg.BackupKeep
	}
	return st, err
}

// secretKey returns the key for the secrets of authenticator apps. It is made on
// the first start with SQLite. With Postgres it must be a setting, because all
// copies of the server need the same one; without it the result is nil.
func secretKey(ctx context.Context, cfg *config.Config, st *store.Store, log *slog.Logger) (key *auth.SecretKey, err error) {
	switch {
	case cfg.SecretKey != "":
		key, err = auth.NewSecretKey(cfg.SecretKey)
	case !st.OnPostgres():
		key, err = auth.LoadSecretKey(filepath.Join(cfg.DataDir, "secret.key"))
	}
	if err != nil {
		return nil, err
	}
	userID, locked, err := st.AnyAppSecret(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return key, nil
	} else if err != nil {
		return nil, err
	}
	if key != nil {
		_, err = key.UnlockApp(locked, userID)
	}
	if key == nil || err != nil {
		log.Error("THE SECRET KEY IS MISSING OR WRONG, so codes from authenticator apps do not work; bring back the old key, or people can use a recovery code and set up their app again")
	}
	return key, nil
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
	if err := auth.ValidatePassword(cfg.AdminPassword, cfg.AdminUsername); err != nil {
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
	u, err := userNamed(ctx, st, fs.Arg(0))
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "New password for %s (visible as you type): ", u.Username)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return err
	}
	password := strings.TrimRight(line, "\r\n")
	if err := auth.ValidatePassword(password, u.Username); err != nil {
		return err
	}
	hash, err := auth.HashPassword(ctx, password)
	if err != nil {
		return err
	}
	enabled := false
	up := store.UserUpdate{PasswordHash: &hash, Disabled: &enabled, NoTwoFactor: true, NoProvider: true}
	if *admin {
		up.IsAdmin = admin
	}
	if _, err := st.UpdateUser(ctx, u.ID, up); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "Password changed. Every session of this account was logged out.")
	if u.TwoFactor {
		fmt.Fprintln(os.Stderr, "Two-factor login is off now. Turn it on again under Settings > Security.")
	}
	if u.OIDCLinked {
		fmt.Fprintln(os.Stderr, "The login provider is disconnected. Log in with the password, then connect it again under Settings > Account.")
	}
	if !cfg.PasswordLogin {
		fmt.Fprintln(os.Stderr, "Password login is off: set DAILYRILL_PASSWORD_LOGIN=true and restart to use it.")
	}
	return nil
}

// importData is for files that are too large to upload.
func importData(ctx context.Context, cfg *config.Config, args []string) error {
	if len(args) != 2 {
		return errors.New("usage: dailyrill import <username> <file>")
	}
	in, err := os.Open(args[1])
	if err != nil {
		return err
	}
	defer in.Close()
	file, err := store.OpenImport(in)
	if err != nil {
		return err
	}
	defer file.Close()
	st, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	u, err := userNamed(ctx, st, args[0])
	if err != nil {
		return err
	}
	loaded, err := st.ImportUserData(ctx, u.ID, file, func(percent int) { fmt.Fprintf(os.Stderr, "\r%d%%", percent) })
	fmt.Fprint(os.Stderr, "\r")
	if err != nil {
		return fmt.Errorf("%w (what was imported so far stays, and the same command continues)", err)
	}
	fmt.Printf("Added %d feeds and %d articles for %s, updated %d articles, skipped %d entries.\n", loaded.Feeds, loaded.Articles, u.Username, loaded.Updated, loaded.Skipped)
	for _, note := range loaded.Notes {
		fmt.Println(note)
	}
	return nil
}

func userNamed(ctx context.Context, st *store.Store, name string) (store.User, error) {
	u, err := st.UserByName(ctx, name)
	if errors.Is(err, store.ErrNotFound) {
		return u, fmt.Errorf("there is no user named %q", name)
	}
	return u, err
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
