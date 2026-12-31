package database

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
)

// EnsureServerID returns the stable installation identity, creating it only
// once. LAN, public HTTPS, and VPN URLs therefore identify the same server.
func EnsureServerID(ctx context.Context, db *sql.DB) (string, error) {
	var existing string
	err := db.QueryRowContext(ctx,
		`SELECT setting_value FROM server_settings WHERE setting_key='server_id'`,
	).Scan(&existing)
	if err == nil {
		return existing, nil
	}
	if err != sql.ErrNoRows {
		return "", fmt.Errorf("read server ID: %w", err)
	}

	candidate, err := newUUID()
	if err != nil {
		return "", err
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO server_settings(setting_key,setting_value)
		VALUES('server_id',?)
		ON CONFLICT(setting_key) DO NOTHING
	`, candidate); err != nil {
		return "", fmt.Errorf("create server ID: %w", err)
	}
	if err := db.QueryRowContext(ctx,
		`SELECT setting_value FROM server_settings WHERE setting_key='server_id'`,
	).Scan(&existing); err != nil {
		return "", fmt.Errorf("read created server ID: %w", err)
	}
	return existing, nil
}

// NewID creates a canonical random UUID for application-owned database rows.
func NewID() (string, error) { return newUUID() }

func newUUID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", fmt.Errorf("generate UUID: %w", err)
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		value[0:4], value[4:6], value[6:8], value[8:10], value[10:16]), nil
}
