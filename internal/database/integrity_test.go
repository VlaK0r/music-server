package database

import (
	"context"
	"strings"
	"testing"
)

func TestCheckIntegrityReportsForeignKeyViolations(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
		t.Fatal(err)
	}
	statements := []string{
		"CREATE TABLE integrity_test_parent (id INTEGER PRIMARY KEY)",
		"CREATE TABLE integrity_test_child (parent_id INTEGER REFERENCES integrity_test_parent(id))",
		"INSERT INTO integrity_test_child(parent_id) VALUES(404)",
	}
	for _, statement := range statements {
		if _, err := conn.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}

	err = CheckIntegrity(ctx, db)
	if err == nil || !strings.Contains(err.Error(), "foreign-key violation") {
		t.Fatalf("CheckIntegrity() error=%v, want a foreign-key violation", err)
	}
}
