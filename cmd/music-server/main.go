package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/VlaK0r/music-server/internal/database"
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
	force := flags.Bool("force", false, "reread tags and recalculate file hashes for every supported audio file")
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
	stats, err := scanner.New(db).ScanRoot(ctx, *rootID, scanner.Options{
		Force:      *force,
		ArtworkDir: *artworkDir,
	})
	fmt.Printf("Run: %s | status: %s | seen: %d | added: %d | updated: %d | skipped: %d | missing: %d | errors: %d\n",
		stats.RunID, stats.Status, stats.FilesSeen, stats.FilesAdded, stats.FilesUpdated,
		stats.FilesSkipped, stats.FilesMissing, stats.Errors)
	return err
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

func usageError() error {
	return fmt.Errorf(
		"usage: music-server version | db migrate|status|check [--path ./data/music.db] | " +
			"library init --root /music [--username owner --name Music] | " +
			"library add-root --library-id ID --root /archive [--name Archive] | " +
			"library scan --root-id ID [--force] (or set MUSIC_DB_PATH)",
	)
}
