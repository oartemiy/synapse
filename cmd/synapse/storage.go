package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/oartemiy/synapse/internal/config"
	"github.com/oartemiy/synapse/internal/projects"
	projectpostgres "github.com/oartemiy/synapse/internal/projects/postgres"
	"github.com/oartemiy/synapse/internal/storage"
)

type storageBackend interface {
	projects.BlobStore
	Check(context.Context, []string, bool, func(storage.Finding)) error
}

func configuredStorage() (map[string]storageBackend, error) {
	roots, err := config.LoadLocalStorages()
	if err != nil {
		return nil, err
	}
	remote, err := config.LoadS3Storages()
	if err != nil {
		return nil, err
	}
	stores := make(map[string]storageBackend, len(roots)+len(remote))
	for key, root := range roots {
		stores[key] = storage.NewLocal(root)
	}
	for key, cfg := range remote {
		if stores[key] != nil {
			return nil, fmt.Errorf("storage backend key %q is configured twice", key)
		}
		store, err := storage.NewS3(cfg)
		if err != nil {
			return nil, fmt.Errorf("configure S3 backend %q: %w", key, err)
		}
		stores[key] = store
	}
	return stores, nil
}

func storageCommand(ctx context.Context, pool *pgxpool.Pool, args []string) error {
	stores, err := configuredStorage()
	if err != nil {
		return err
	}
	switch {
	case len(args) > 0 && args[0] == "attach":
		return attachStorage(ctx, pool, stores, args[1:])
	case len(args) > 0 && args[0] == "check":
		return checkStorage(ctx, pool, stores, args[1:])
	default:
		return errors.New("usage: synapse storage [attach | check]")
	}
}

func attachStorage(ctx context.Context, pool *pgxpool.Pool, stores map[string]storageBackend, args []string) error {
	options := flag.NewFlagSet("storage attach", flag.ContinueOnError)
	projectID := options.String("project", "", "existing project ID")
	backend := options.String("backend", "", "configured backend key")
	label := options.String("label", "", "display name (defaults to backend key)")
	class := options.String("class", "hot", "hot or online cold")
	isDefault := options.Bool("default", false, "use as the default for uploads")
	if err := options.Parse(args); err != nil {
		return err
	}
	if options.NArg() != 0 || *projectID == "" || stores[*backend] == nil || (*class != "hot" && *class != "cold") || (*isDefault && *class != "hot") {
		return errors.New("provide --project and a configured --backend, with class hot or cold")
	}
	name := strings.TrimSpace(*label)
	if name == "" {
		name = *backend
	}
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > 120 || strings.ContainsAny(name, "\r\n\x00") {
		return errors.New("invalid storage label")
	}
	connection, err := projectpostgres.AttachStorage(ctx, pool, *projectID, projects.StorageConnection{
		BackendKey: *backend, Label: name, Class: *class, IsDefault: *isDefault,
	})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(os.Stdout, connection.ID)
	return err
}

func checkStorage(ctx context.Context, pool *pgxpool.Pool, stores map[string]storageBackend, args []string) error {
	options := flag.NewFlagSet("storage check", flag.ContinueOnError)
	backend := options.String("backend", "", "configured backend key")
	apply := options.Bool("apply", false, "remove staged and unreferenced objects while all writers are stopped")
	if err := options.Parse(args); err != nil {
		return err
	}
	store := stores[*backend]
	if options.NArg() != 0 || store == nil {
		return errors.New("provide a configured --backend")
	}
	keys, err := projectpostgres.ListStoredObjectKeys(ctx, pool, *backend)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var reportErr error
	err = store.Check(ctx, keys, *apply, func(finding storage.Finding) {
		if reportErr == nil {
			_, reportErr = fmt.Fprintf(os.Stdout, "%s %s\n", finding.Kind, finding.Key)
			if reportErr != nil {
				cancel()
			}
		}
	})
	return errors.Join(err, reportErr)
}
