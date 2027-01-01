package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/VlaK0r/music-server/internal/database"
	"github.com/VlaK0r/music-server/internal/httpapi"
	"github.com/VlaK0r/music-server/internal/library"
	"github.com/VlaK0r/music-server/internal/scanner"
)

const version = "0.2.0-dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return usageError()
	}
	if args[0] == "version" || args[0] == "--version" || args[0] == "-v" {
		fmt.Println(version)
		return nil
	}
	switch args[0] {
	case "db":
		return runDB(args[1:])
	case "library":
		return runLibrary(args[1:])
	case "serve":
		return runServe(args[1:])
	case "healthcheck":
		return runHealthcheck(args[1:])
	default:
		return usageError()
	}
}

func runDB(args []string) error {
	if len(args) == 0 {
		return usageError()
	}
	action := args[0]
	if action != "migrate" && action != "status" && action != "check" {
		return usageError()
	}

	flags := newFlags("db " + action)
	databasePath := flags.String("path", defaultDBPath(), "SQLite database file path")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", flags.Args())
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := database.Open(ctx, *databasePath)
	if err != nil {
		return err
	}
	defer db.Close()

	switch action {
	case "migrate":
		items, err := database.Migrate(ctx, db)
		if err != nil {
			return err
		}
		for _, item := range items {
			state := "pending"
			if item.Applied {
				state = "applied"
			}
			fmt.Printf("%04d %-8s %s\n", item.Version, state, item.Name)
		}
		return nil
	case "status":
		items, err := database.Status(ctx, db)
		if err != nil {
			return err
		}
		for _, item := range items {
			state := "pending"
			if item.Applied {
				state = "applied"
			}
			fmt.Printf("%04d %-8s %s\n", item.Version, state, item.Name)
		}
		return nil
	case "check":
		if err := database.CheckIntegrity(ctx, db); err != nil {
			return err
		}
		fmt.Println("SQLite integrity and foreign-key checks passed")
		return nil
	default:
		return errors.New("unreachable database command")
	}
}

func runLibrary(args []string) error {
	if len(args) == 0 {
		return usageError()
	}
	action := args[0]
	switch action {
	case "init":
		return runLibraryInit(args[1:])
	case "add-root":
		return runLibraryAddRoot(args[1:])
	case "scan":
		return runLibraryScan(args[1:])
	default:
		return usageError()
	}
}

func runLibraryInit(args []string) error {
	flags := newFlags("library init")
	databasePath := flags.String("path", defaultDBPath(), "SQLite database file path")
	username := flags.String("username", "owner", "initial owner username")
	libraryName := flags.String("name", "Music", "library display name")
	rootPath := flags.String("root", "", "existing absolute music directory")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", flags.Args())
	}
	password := os.Getenv("MUSIC_ADMIN_PASSWORD")
	if password == "" {
		return fmt.Errorf("MUSIC_ADMIN_PASSWORD must be set; the password is deliberately not accepted as a command-line argument")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := database.Open(ctx, *databasePath)
	if err != nil {
		return err
	}
	defer db.Close()

	if _, err := database.Migrate(ctx, db); err != nil {
		return fmt.Errorf("apply database migrations before setup: %w", err)
	}
	serverID, err := database.EnsureServerID(ctx, db)
	if err != nil {
		return err
	}
	result, err := library.Initialize(ctx, db, *username, password, *libraryName, *rootPath)
	if err != nil {
		return err
	}
	fmt.Printf("Server ID: %s\nOwner ID: %s\nLibrary ID: %s\nLibrary root ID: %s\n",
		serverID, result.UserID, result.LibraryID, result.RootID)
	fmt.Println("Initial library setup completed. Keep the IDs above for future administration.")
	return nil
}

func runLibraryAddRoot(args []string) error {
	flags := newFlags("library add-root")
	databasePath := flags.String("path", defaultDBPath(), "SQLite database file path")
	libraryID := flags.String("library-id", "", "target library ID")
	rootPath := flags.String("root", "", "existing absolute directory")
	displayName := flags.String("name", "", "library root display name")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", flags.Args())
	}
	if *libraryID == "" || *rootPath == "" {
		return fmt.Errorf("--library-id and --root are required")
	}
	if !filepath.IsAbs(*rootPath) {
		return fmt.Errorf("--root must be an absolute path")
	}
	rootPathValue := filepath.Clean(*rootPath)
	info, err := os.Lstat(rootPathValue)
	if err != nil {
		return fmt.Errorf("inspect library root: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("library root must be an existing directory and not a symbolic link")
	}
	if *displayName == "" {
		*displayName = filepath.Base(rootPathValue)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := database.Open(ctx, *databasePath)
	if err != nil {
		return err
	}
	defer db.Close()

	id, err := database.NewID()
	if err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO library_roots(id,library_id,configured_path,display_name) VALUES(?,?,?,?)`,
		id, *libraryID, rootPathValue, *displayName); err != nil {
		return fmt.Errorf("add library root: %w", err)
	}
	fmt.Printf("Library root ID: %s\n", id)
	return nil
}

func runLibraryScan(args []string) error {
	flags := newFlags("library scan")
	databasePath := flags.String("path", defaultDBPath(), "SQLite database file path")
	rootID := flags.String("root-id", "", "configured library root ID")
	force := flags.Bool("force", false, "reread tags and metadata for every supported audio file")
	workers := flags.Int("workers", 0, "metadata reader workers (0 selects a CPU-aware default)")
	artworkDir := flags.String("artwork-dir", defaultArtworkPath(), "directory for embedded artwork cache")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", flags.Args())
	}
	if *rootID == "" {
		return fmt.Errorf("--root-id is required")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, err := database.Open(ctx, *databasePath)
	if err != nil {
		return err
	}
	defer db.Close()

	fmt.Printf("Scanning library root %s...\n", *rootID)
	scanStarted := time.Now()
	var progressMu sync.Mutex
	latestProgress := scanner.Stats{RootID: *rootID, Status: "running"}
	progressStop := make(chan struct{})
	progressStopped := make(chan struct{})
	go func() {
		defer close(progressStopped)
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				progressMu.Lock()
				snapshot := latestProgress
				progressMu.Unlock()
				printScanProgress(snapshot, scanStarted)
			case <-progressStop:
				return
			}
		}
	}()

	stats, err := scanner.New(db).ScanRoot(ctx, *rootID, scanner.Options{
		Force:      *force,
		Workers:    *workers,
		ArtworkDir: *artworkDir,
		OnProgress: func(snapshot scanner.Stats) {
			progressMu.Lock()
			latestProgress = snapshot
			progressMu.Unlock()
		},
	})
	close(progressStop)
	<-progressStopped
	fmt.Printf("Run: %s | status: %s | seen: %d | added: %d | updated: %d | skipped: %d | missing: %d | errors: %d\n",
		stats.RunID, stats.Status, stats.FilesSeen, stats.FilesAdded, stats.FilesUpdated,
		stats.FilesSkipped, stats.FilesMissing, stats.Errors)
	return err
}

func printScanProgress(stats scanner.Stats, startedAt time.Time) {
	elapsed := time.Since(startedAt)
	seconds := elapsed.Seconds()
	rate := 0.0
	if seconds > 0 {
		rate = float64(stats.FilesSeen) / seconds
	}
	fmt.Fprintf(os.Stderr,
		"[scan +%s] committed=%d discovered=%d added=%d updated=%d skipped=%d errors=%d rate=%.1f files/s last=%q\n",
		elapsed.Round(time.Second), stats.FilesSeen, stats.FilesDiscovered,
		stats.FilesAdded, stats.FilesUpdated, stats.FilesSkipped, stats.Errors,
		rate, stats.CurrentPath,
	)
}

func runServe(args []string) error {
	flags := newFlags("serve")
	databasePath := flags.String("path", defaultDBPath(), "SQLite database file path")
	listenAddress := flags.String("listen", envOrDefault("MUSIC_LISTEN_ADDR", ":8080"), "HTTP listen address")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", flags.Args())
	}

	startupCtx, cancelStartup := context.WithTimeout(context.Background(), 30*time.Second)
	db, err := database.Open(startupCtx, *databasePath)
	if err != nil {
		cancelStartup()
		return err
	}
	if _, err := database.Migrate(startupCtx, db); err != nil {
		cancelStartup()
		_ = db.Close()
		return fmt.Errorf("apply database migrations: %w", err)
	}
	recoveredAt := time.Now().UTC().Format(time.RFC3339Nano)
	recovered, err := db.ExecContext(startupCtx, `
		UPDATE scan_runs
		SET status='failed',finished_at=?,updated_at=?,
		    last_error='API scan interrupted by a previous server process; start a new scan to retry.'
		WHERE requested_via='api' AND status IN ('queued','running')
	`, recoveredAt, recoveredAt)
	if err != nil {
		cancelStartup()
		_ = db.Close()
		return fmt.Errorf("recover interrupted API scans: %w", err)
	}
	if count, countErr := recovered.RowsAffected(); countErr == nil && count > 0 {
		log.Printf("marked %d interrupted API scan(s) as failed", count)
	}
	serverID, err := database.EnsureServerID(startupCtx, db)
	cancelStartup()
	if err != nil {
		_ = db.Close()
		return err
	}
	defer db.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	apiHandler := httpapi.NewHandlerWithContext(ctx, db, serverID, version, defaultArtworkPath())
	server := &http.Server{
		Addr:              *listenAddress,
		Handler:           apiHandler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	serveErr := make(chan error, 1)
	go func() {
		log.Printf("music-server %s listening on %s (server_id=%s)", version, *listenAddress, serverID)
		serveErr <- server.ListenAndServe()
	}()

	select {
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = apiHandler.Shutdown(shutdownCtx)
			return fmt.Errorf("HTTP server: %w", err)
		}
		return nil
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			_ = server.Close()
			_ = apiHandler.Shutdown(shutdownCtx)
			return fmt.Errorf("shutdown HTTP server: %w", err)
		}
		if err := apiHandler.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("stop background scans: %w", err)
		}
		if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("HTTP server: %w", err)
		}
		return nil
	}
}

func runHealthcheck(args []string) error {
	flags := newFlags("healthcheck")
	url := flags.String("url", "http://127.0.0.1:8080/healthz", "health endpoint URL")
	timeout := flags.Duration("timeout", 2*time.Second, "HTTP request timeout")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", flags.Args())
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, *url, nil)
	if err != nil {
		return fmt.Errorf("create health request: %w", err)
	}
	response, err := (&http.Client{Timeout: *timeout}).Do(request)
	if err != nil {
		return fmt.Errorf("health request failed: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("health endpoint returned HTTP %d", response.StatusCode)
	}
	return nil
}

func newFlags(name string) *flag.FlagSet {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	return flags
}

func defaultDBPath() string {
	if path := os.Getenv("MUSIC_DB_PATH"); path != "" {
		return path
	}
	return "./data/music.db"
}

func defaultArtworkPath() string {
	if path := os.Getenv("MUSIC_ARTWORK_PATH"); path != "" {
		return path
	}
	return "./data/artwork"
}

func envOrDefault(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func usageError() error {
	return fmt.Errorf(
		"usage: music-server version | serve [--listen :8080] [--path ./data/music.db] | healthcheck [--url URL] | " +
			"db migrate|status|check [--path ./data/music.db] | " +
			"library init --root /music [--username owner --name Music] | " +
			"library add-root --library-id ID --root /archive [--name Archive] | " +
			"library scan --root-id ID [--force] [--workers N] (or set MUSIC_DB_PATH)",
	)
}
