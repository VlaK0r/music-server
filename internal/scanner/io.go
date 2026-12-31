package scanner

import (
	"github.com/VlaK0r/music-server/internal/database"
	"github.com/VlaK0r/music-server/internal/metadata"
)

func readMetadata(path string) (metadata.File, error) {
	return metadata.ReadWithoutArtwork(path)
}

func newID() (string, error) {
	return database.NewID()
}
