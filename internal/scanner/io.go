package scanner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"

	"github.com/VlaK0r/music-server/internal/database"
	"github.com/VlaK0r/music-server/internal/metadata"
)

func readMetadata(path string) (metadata.File, error) {
	return metadata.Read(path)
}

func newID() (string, error) {
	return database.NewID()
}

func hashFile(ctx context.Context, path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open file for content hash: %w", err)
	}
	defer file.Close()

	hash := sha256.New()
	buffer := make([]byte, 1024*1024)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, readErr := file.Read(buffer)
		if n > 0 {
			if _, err := hash.Write(buffer[:n]); err != nil {
				return "", fmt.Errorf("hash audio file: %w", err)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", fmt.Errorf("read audio file for content hash: %w", readErr)
		}
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
