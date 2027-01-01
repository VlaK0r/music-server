package main

import (
	"context"
	"fmt"
	"time"

	"github.com/VlaK0r/music-server/internal/database"
)

// runDBCheck has a deliberately longer default timeout than ordinary DB
// maintenance commands: a full integrity_check must read every database page.
func runDBCheck(args []string) error {
	flags := newFlags("db check")
	databasePath := flags.String("path", defaultDBPath(), "SQLite database file path")
	timeout := flags.Duration("timeout", 15*time.Minute, "maximum integrity check duration")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", flags.Args())
	}
	if *timeout <= 0 {
		return fmt.Errorf("--timeout must be greater than zero")
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	db, err := database.Open(ctx, *databasePath)
	if err != nil {
		return err
	}
	defer db.Close()

	startedAt := time.Now()
	if err := database.CheckIntegrity(ctx, db); err != nil {
		return err
	}
	fmt.Printf("SQLite integrity and foreign-key checks passed (%.1fs)\n", time.Since(startedAt).Seconds())
	return nil
}
