package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/term"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/app"
	"github.com/oartemiy/synapse/internal/config"
	"github.com/oartemiy/synapse/internal/database"
	"github.com/oartemiy/synapse/internal/identity"
	identitypostgres "github.com/oartemiy/synapse/internal/identity/postgres"
	"github.com/oartemiy/synapse/internal/projects"
	projectpostgres "github.com/oartemiy/synapse/internal/projects/postgres"
	"github.com/oartemiy/synapse/internal/provider"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	stop()
	if err != nil {
		slog.Error("synapse", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	switch {
	case len(args) == 0, len(args) == 1 && args[0] == "migrate", len(args) == 2 && args[0] == "create-admin", len(args) > 0 && args[0] == "storage":
	default:
		return errors.New("usage: synapse [migrate | create-admin USERNAME | storage COMMAND]")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return errors.New("DATABASE_URL is required")
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return errors.New("invalid database configuration")
	}
	defer pool.Close()
	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := database.Migrate(startup, pool); err != nil {
		return errors.New("database migration failed")
	}
	switch {
	case len(args) == 0:
		return runPortal(ctx, startup, pool)
	case args[0] == "migrate":
		return nil
	case args[0] == "create-admin":
		return createAdmin(ctx, identitypostgres.NewService(pool, 0), args[1])
	default:
		return storageCommand(ctx, pool, args[1:])
	}
}

func runPortal(ctx, startup context.Context, pool *pgxpool.Pool) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	backends, err := configuredStorage()
	if err != nil {
		return err
	}
	stores := make(map[string]projects.BlobStore, len(backends))
	for key, backend := range backends {
		stores[key] = backend
	}
	projectService := projects.NewWithStorage(projectpostgres.NewRepository(pool), stores)
	ids := identitypostgres.NewService(pool, cfg.SessionTTL)
	oidc, err := provider.New(startup, pool, cfg)
	if err != nil {
		return fmt.Errorf("configure OIDC provider: %w", err)
	}
	server := &http.Server{
		Addr: cfg.Listen, Handler: app.NewHandler(cfg, ids, projectService, oidc),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 15 * time.Second, IdleTimeout: time.Minute,
	}
	purgeContext, stopPurge := context.WithCancel(ctx)
	purgeDone := make(chan struct{})
	go func() {
		defer close(purgeDone)
		purge(purgeContext, ids, oidc)
	}()
	slog.Info("portal listening", "issuer", cfg.Issuer)
	err = serveHTTP(ctx, server)
	stopPurge()
	<-purgeDone
	return err
}

func serveHTTP(ctx context.Context, server *http.Server) error {
	listenDone := make(chan error, 1)
	go func() {
		err := server.ListenAndServe()
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		listenDone <- err
	}()
	select {
	case err := <-listenDone:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		err := server.Shutdown(shutdown)
		if err != nil {
			err = errors.Join(err, server.Close())
		}
		return errors.Join(err, <-listenDone)
	}
}

func purge(ctx context.Context, ids *identity.Service, oidc *provider.Provider) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		if err := errors.Join(ids.Purge(ctx), oidc.Purge(ctx)); err != nil && ctx.Err() == nil {
			slog.Error("purge expired authentication state failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func createAdmin(ctx context.Context, ids *identity.Service, username string) error {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return errors.New("create-admin requires an interactive terminal")
	}
	_, _ = fmt.Fprint(os.Stderr, "Administrator password: ")
	password, err := term.ReadPassword(fd)
	_, _ = fmt.Fprintln(os.Stderr)
	if err != nil {
		return err
	}
	defer clear(password)
	_, _ = fmt.Fprint(os.Stderr, "Confirm password: ")
	confirmation, err := term.ReadPassword(fd)
	_, _ = fmt.Fprintln(os.Stderr)
	if err != nil {
		return err
	}
	defer clear(confirmation)
	if !bytes.Equal(password, confirmation) {
		return errors.New("passwords do not match")
	}
	if _, err := ids.Create(ctx, username, string(password), acl.Admin); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(os.Stdout, "Administrator created")
	return nil
}
