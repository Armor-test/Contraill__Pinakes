package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Contraill/Pinakes/backend/internal/api"
	"github.com/Contraill/Pinakes/backend/internal/auth"
	"github.com/Contraill/Pinakes/backend/internal/config"
	"github.com/Contraill/Pinakes/backend/internal/drive"
	"github.com/Contraill/Pinakes/backend/internal/keys"
	"github.com/Contraill/Pinakes/backend/internal/recovery"
	"github.com/Contraill/Pinakes/backend/internal/storage"
	"github.com/Contraill/Pinakes/backend/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func main() {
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
	if len(os.Args) > 1 && os.Args[1] == "restore" {
		if err := restore(); err != nil {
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

// restore loads an encrypted recovery bundle (stdin) into the configured, empty
// database and installs its master key in PINAKES_DATA_DIR.
func restore() error {
	plain, err := openBundle()
	if err != nil {
		return err
	}
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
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

func fakeDriveAccount(ctx context.Context, st *store.Store) (bson.ObjectID, error) {
	const email = "fake-drive@pinakes.invalid"
	if acc, err := st.DriveByEmail(ctx, email); err == nil {
		return acc.ID, nil
	}
	acc := &store.DriveAccount{ID: bson.NewObjectID(), Email: email, Status: store.DriveActive}
	return acc.ID, st.CreateDrive(ctx, acc)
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

	setupToken := ""
	hasOwner, err := st.HasOwner(connectCtx)
	if err != nil {
		return err
	}
	if !hasOwner {
		setupToken = cfg.SetupToken
		if setupToken == "" {
			setupToken = auth.NewToken()
		}
		slog.Warn("no owner yet: open the web UI and use this setup token", "setup_token", setupToken)
	}

	keyPath := filepath.Join(cfg.DataDir, "master.key")
	master, created, err := keys.LoadOrCreate(keyPath)
	if err != nil {
		return fmt.Errorf("master key: %w", err)
	}
	if created {
		slog.Warn("created a new master key; without it stored files cannot be decrypted. Download a recovery bundle (Settings) and keep it offline", "path", keyPath)
	}
	if err := st.EnsureKeyCheck(connectCtx, master.Check()); err != nil {
		return fmt.Errorf("%w (%s)", err, keyPath)
	}

	a := api.New(cfg, st, setupToken)
	a.Keys = master
	var drives storage.Providers = &storage.StaticPool{}
	if os.Getenv("PINAKES_FAKE_DRIVE") == "1" {
		// Test stacks only: one in-memory account so E2E can exercise uploads
		// and sharing without Google. Everything stored is lost on restart.
		slog.Warn("PINAKES_FAKE_DRIVE=1: files are kept in memory and lost on restart; never use this in production")
		id, err := fakeDriveAccount(connectCtx, st)
		if err != nil {
			return err
		}
		drives = &storage.StaticPool{Providers: map[bson.ObjectID]drive.Provider{id: drive.NewFakeDrive(0)}}
	} else if cfg.GoogleID != "" && cfg.GoogleSecret != "" {
		a.OAuth = drive.OAuthConfig(cfg.GoogleID, cfg.GoogleSecret, cfg.OAuthRedirectURL)
		a.Pool = &storage.GooglePool{Store: st, Keys: master, OAuth: a.OAuth}
		drives = a.Pool
	} else {
		slog.Warn("PINAKES_GOOGLE_CLIENT_ID/SECRET not set: Drive accounts cannot be connected")
	}
	a.Engine = &storage.Engine{Store: st, Keys: master, Drives: drives}
	go a.Engine.RunGC(ctx, 5*time.Minute)

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           a.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	slog.Info("pinakes listening", "addr", cfg.Addr)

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
