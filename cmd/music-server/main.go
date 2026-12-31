package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/VlaK0r/music-server/internal/database"
)

const version = "0.1.0-dev"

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
	if args[0] != "db" || len(args) < 2 {
		return usageError()
	}

	action := args[1]
	if action != "migrate" && action != "status" && action != "check" {
		return usageError()
	}

	defaultPath := os.Getenv("MUSIC_DB_PATH")
	if defaultPath == "" {
		defaultPath = "./data/music.db"
	}
	flags := flag.NewFlagSet("db "+action, flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	databasePath := flags.String("path", defaultPath, "SQLite database file path")
	if err := flags.Parse(args[2:]); err != nil {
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

func usageError() error {
	return fmt.Errorf("usage: music-server version | db migrate|status|check [--path ./data/music.db] (or set MUSIC_DB_PATH)")
}
