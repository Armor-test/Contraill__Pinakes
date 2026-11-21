package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Contraill/Pinakes/backend/internal/api"
	"github.com/Contraill/Pinakes/backend/internal/auth"
	"github.com/Contraill/Pinakes/backend/internal/config"
	"github.com/Contraill/Pinakes/backend/internal/drive"
	"github.com/Contraill/Pinakes/backend/internal/keys"
	"github.com/Contraill/Pinakes/backend/internal/recovery"
	"github.com/Contraill/Pinakes/backend/internal/setup"
	"github.com/Contraill/Pinakes/backend/internal/storage"
	"github.com/Contraill/Pinakes/backend/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// version is set at build time from the repository's VERSION file.
var version = "dev"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println(version)
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "init" {
		// One-shot init container (root): data directory ownership and database passwords.
		if err := setup.Prepare(cmp.Or(os.Getenv("PINAKES_DATA_DIR"), "/data"), cmp.Or(os.Getenv("PINAKES_SECRETS_DIR"), "/secrets")); err != nil {
			fmt.Fprintln(os.Stderr, "init failed:", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		cfg, _ := config.FromEnv()
		os.Exit(healthcheck(cfg.Addr))
	}
	if len(os.Args) > 1 && os.Args[1] == "recovery-decrypt" {
		os.Exit(recoveryDecrypt())
	}
	if len(os.Args) > 1 && os.Args[1] == "reset-password" {
		if err := resetPassword(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "reset-password failed:", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "backup" {
		if err := backup(); err != nil {
			fmt.Fprintln(os.Stderr, "backup failed:", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "restore" {
		if err := restore(slices.Contains(os.Args[2:], "--dry-run")); err != nil {
			fmt.Fprintln(os.Stderr, "restore failed:", err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		slog.Error("fatal", "error", err)
		os.Exit(1)
	}
}

// healthcheck lets the distroless image (no curl) report container health.
func healthcheck(addr string) int {
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	c := http.Client{Timeout: 3 * time.Second}
	res, err := c.Get("http://" + addr + "/api/v1/health")
	if err != nil {
		return 1
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

// resetPassword sets a new password for a user (the owner included) from the
// server side, e.g. `docker exec pinakes /pinakes reset-password owner`. The
// password comes from PINAKES_NEW_PASSWORD or is generated and printed once.
// All of the user's sessions end.
func resetPassword(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: pinakes reset-password <username>")
	}
	pass := os.Getenv("PINAKES_NEW_PASSWORD")
	generated := pass == ""
	if generated {
		pass = auth.TemporaryPassword()
	}
	if !auth.ValidPassword(pass) {
		return fmt.Errorf("the password must be at least %d characters", auth.MinPasswordLength)
	}
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	mongoURI, err := cfg.MongoConnURI()
	if err != nil {
		return err
	}
	st, err := store.Connect(ctx, mongoURI, cfg.MongoDB)
	if err != nil {
		return err
	}
	defer st.Close(context.Background())
	u, err := st.UserByUsername(ctx, strings.ToLower(strings.TrimSpace(args[0])))
	if err != nil {
		return fmt.Errorf("user %q: %w", args[0], err)
	}
	hash, err := auth.HashPassword(pass)
	if err != nil {
		return err
	}
	if err := st.SetPassword(ctx, u.ID, hash); err != nil {
		return err
	}
	st.Audit(ctx, store.AuditEvent{Actor: "cli", Action: "password.reset", Target: u.Username})
	if generated {
		fmt.Printf("New password for %s: %s\n", u.Username, pass)
	} else {
		fmt.Printf("Password for %s updated.\n", u.Username)
	}
	if u.Disabled {
		fmt.Fprintln(os.Stderr, "note: this account is disabled; the owner can enable it under Users")
	}
	return nil
}

// connectCLI opens the configured database for a subcommand.
func connectCLI(ctx context.Context) (*store.Store, config.Config, error) {
	cfg, err := config.FromEnv()
	if err != nil {
		return nil, cfg, err
	}
	mongoURI, err := cfg.MongoConnURI()
	if err != nil {
		return nil, cfg, err
	}
	st, err := store.Connect(ctx, mongoURI, cfg.MongoDB)
	return st, cfg, err
}

// backup writes an encrypted recovery bundle to stdout, for scheduled
// backups: `docker exec --env-file backup.env pinakes /pinakes backup > file`.
// The passphrase comes from PINAKES_RECOVERY_PASSPHRASE.
func backup() error {
	pass := os.Getenv("PINAKES_RECOVERY_PASSPHRASE")
	if len([]rune(pass)) < 12 {
		return errors.New("set PINAKES_RECOVERY_PASSPHRASE (at least 12 characters)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	st, cfg, err := connectCLI(ctx)
	if err != nil {
		return err
	}
	defer st.Close(context.Background())
	b, err := os.ReadFile(filepath.Join(cfg.DataDir, "master.key"))
	if err != nil {
		return fmt.Errorf("master key: %w", err)
	}
	master, err := keys.Parse(strings.TrimSpace(string(b)))
	if err != nil {
		return err
	}
	if err := st.EnsureKeyCheck(ctx, master.Check()); err != nil {
		return err
	}
	plain, err := recovery.Export(ctx, st, master)
	if err != nil {
		return err
	}
	env, err := keys.SealPassphrase(pass, plain)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(os.Stdout).Encode(env); err != nil {
		return err
	}
	st.Audit(ctx, store.AuditEvent{Actor: "cli", Action: "recovery.backup"})
	return nil
}

// restore loads an encrypted recovery bundle (stdin) into the configured, empty
// database and installs its master key in PINAKES_DATA_DIR. With --dry-run it
// only validates the bundle against this version and the database.
func restore(dryRun bool) error {
	plain, err := openBundle()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	st, cfg, err := connectCLI(ctx)
	if err != nil {
		return err
	}
	defer st.Close(context.Background())
	if dryRun {
		p, err := recovery.Check(ctx, st, plain)
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "bundle v%d from %s is valid; would restore %v into %q (resume of an interrupted restore: %v)\n",
			p.Version, p.CreatedAt.Format(time.RFC3339), p.Counts, cfg.MongoDB, p.Resume)
		return nil
	}
	counts, err := recovery.Restore(ctx, st, plain, cfg.DataDir)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "restored %v into %q; master key in %s\n", counts, cfg.MongoDB, cfg.DataDir)
	return nil
}

func openBundle() ([]byte, error) {
	pass := os.Getenv("PINAKES_RECOVERY_PASSPHRASE")
	if pass == "" {
		return nil, errors.New("set PINAKES_RECOVERY_PASSPHRASE and pass the bundle on stdin")
	}
	var env keys.Envelope
	if err := json.NewDecoder(os.Stdin).Decode(&env); err != nil {
		return nil, fmt.Errorf("not a recovery bundle: %w", err)
	}
	return keys.OpenPassphrase(pass, &env)
}

// recoveryDecrypt reads an encrypted recovery bundle on stdin and writes the
// plaintext JSON to stdout. The passphrase comes from PINAKES_RECOVERY_PASSPHRASE.
func recoveryDecrypt() int {
	plain, err := openBundle()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if _, err := os.Stdout.Write(plain); err != nil {
		return 1
	}
	return 0
}

// fakeDriveAccount gives a test stack one ready account, connected through
// the fake connector exactly like a real consent would.
func fakeDriveAccount(ctx context.Context, st *store.Store, pool *storage.Pool) error {
	const email = "fake-drive@pinakes.invalid"
	id := drive.FakeIdentity(email)
	if _, err := st.DriveByGoogleID(ctx, id.GoogleID); err == nil {
		return nil
	}
	tok, err := pool.Connector.Exchange(ctx, email, "")
	if err != nil {
		return err
	}
	acc := &store.DriveAccount{ID: bson.NewObjectID(), GoogleID: id.GoogleID, Email: email, DisplayName: id.DisplayName, FolderID: "fake-folder"}
	acc.Token = pool.SealToken(acc.ID, tok)
	return st.CreateDrive(ctx, acc)
}

func run() error {
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}
	if cfg.ClientIPHeader != "" && len(cfg.TrustedProxies) == 0 {
		slog.Warn("PINAKES_CLIENT_IP_HEADER is ignored until PINAKES_TRUSTED_PROXIES lists the proxy addresses")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	connectCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	mongoURI, err := cfg.MongoConnURI()
	if err != nil {
		return err
	}
	st, err := store.Connect(connectCtx, mongoURI, cfg.MongoDB)
	if err != nil {
		return err
	}
	defer st.Close(context.Background())

	if n, err := st.UserCount(connectCtx); err != nil {
		return err
	} else if n == 0 {
		slog.Info("fresh installation: open the web UI and register; the first account becomes the owner")
	}

	keyPath := filepath.Join(cfg.DataDir, "master.key")
	master, created, err := keys.LoadOrCreate(keyPath)
	if err != nil {
		return fmt.Errorf("master key: %w", err)
	}
	if created {
		slog.Warn("created a new master key; without it stored files cannot be decrypted. Download a recovery bundle (Settings) and keep it offline", "path", keyPath)
	}
	if err := recovery.CheckStartup(connectCtx, st); err != nil {
		return err
	}
	if err := st.EnsureKeyCheck(connectCtx, master.Check()); err != nil {
		return fmt.Errorf("%w (%s)", err, keyPath)
	}
	// A crash mid-upload leaves its chunk reservation behind; nothing is in flight yet.
	if n, err := st.ResetDriveReservations(connectCtx); err != nil {
		return err
	} else if n > 0 {
		slog.Warn("released chunk reservations left by an interrupted run", "accounts", n)
	}

	a := api.New(cfg, st)
	a.Keys = master
	var drives storage.Providers = &storage.StaticPool{}
	switch {
	case os.Getenv("PINAKES_FAKE_DRIVE") == "1":
		// Test stacks only: simulated Google consent and in-memory Drives, so
		// E2E can exercise connecting, reauthorizing, uploads and sharing.
		// Everything stored is lost on restart.
		slog.Warn("PINAKES_FAKE_DRIVE=1: simulated Google accounts in memory; never use this in production")
		a.Connector = drive.NewFakeConnector("/api/v1/dev/fake-google")
		a.Pool = &storage.Pool{Store: st, Keys: master, Connector: a.Connector}
		if err := fakeDriveAccount(connectCtx, st, a.Pool); err != nil {
			return err
		}
		drives = a.Pool
	case cfg.GoogleID != "" && cfg.GoogleSecret != "":
		a.Connector = drive.NewGoogleConnector(cfg.GoogleID, cfg.GoogleSecret, cfg.OAuthRedirectURL)
		a.Pool = &storage.Pool{Store: st, Keys: master, Connector: a.Connector}
		drives = a.Pool
	default:
		slog.Warn("PINAKES_GOOGLE_CLIENT_ID/SECRET not set: Drive accounts cannot be connected")
	}
	a.Engine = &storage.Engine{Store: st, Keys: master, Drives: drives, Limits: storage.Limits{DailyEgressBytes: cfg.DailyEgressBytes}}
	a.Version = version
	go a.Engine.RunGC(ctx, 5*time.Minute)
	go a.Engine.RunJobs(ctx, 30*time.Second)

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           a.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	slog.Info("pinakes listening", "addr", cfg.Addr, "version", version)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
