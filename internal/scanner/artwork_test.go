package scanner

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"go.senan.xyz/taglib"
)

func TestScanRootStoresEmbeddedArtworkOutsideMusicRoot(t *testing.T) {
	db, rootID := openScannerTestDB(t)
	ctx := context.Background()
	var root string
	if err := db.QueryRowContext(ctx,
		`SELECT configured_path FROM library_roots WHERE id=?`, rootID).Scan(&root); err != nil {
		t.Fatal(err)
	}
	audioPath := filepath.Join(root, "Artist", "Album", "cover.flac")
	makeTaggedFlac(t, audioPath)

	cover := image.NewRGBA(image.Rect(0, 0, 32, 24))
	for y := 0; y < 24; y++ {
		for x := 0; x < 32; x++ {
			cover.Set(x, y, color.RGBA{R: 30, G: uint8(y * 6), B: uint8(x * 4), A: 255})
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, cover); err != nil {
		t.Fatal(err)
	}
	if err := taglib.WriteImage(audioPath, encoded.Bytes()); err != nil {
		t.Fatalf("write test cover: %v", err)
	}

	cache := filepath.Join(t.TempDir(), "artwork-cache")
	stats, err := New(db).ScanRoot(ctx, rootID, Options{ArtworkDir: cache})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if stats.FilesAdded != 1 || stats.Errors != 0 {
		t.Fatalf("unexpected scan stats: %+v", stats)
	}

	var artworkID, relativePath, mimeType string
	var width, height int
	if err := db.QueryRowContext(ctx, `
		SELECT a.id,a.cache_relative_path,a.mime_type,a.width,a.height
		FROM artwork_assets a
		JOIN audio_file_artwork fa ON fa.artwork_id=a.id
		JOIN audio_files f ON f.id=fa.audio_file_id
		WHERE f.library_root_id=?
	`, rootID).Scan(&artworkID, &relativePath, &mimeType, &width, &height); err != nil {
		t.Fatalf("read stored artwork asset: %v", err)
	}
	if artworkID == "" || mimeType != "image/png" || width != 32 || height != 24 {
		t.Fatalf("unexpected artwork record: id=%q mime=%q size=%dx%d", artworkID, mimeType, width, height)
	}
	cachedPath := filepath.Join(cache, filepath.FromSlash(relativePath))
	cached, err := os.ReadFile(cachedPath)
	if err != nil {
		t.Fatalf("read cached image: %v", err)
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(cached))
	if err != nil || format != "png" || config.Width != 32 || config.Height != 24 {
		t.Fatalf("cached image invalid: config=%+v format=%q err=%v", config, format, err)
	}

	var fileLinks, releaseLinks, groupLinks int
	if err := db.QueryRow(`SELECT COUNT(*) FROM audio_file_artwork WHERE artwork_id=?`, artworkID).Scan(&fileLinks); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM release_artwork WHERE artwork_id=?`, artworkID).Scan(&releaseLinks); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM release_group_artwork WHERE artwork_id=?`, artworkID).Scan(&groupLinks); err != nil {
		t.Fatal(err)
	}
	if fileLinks != 1 || releaseLinks != 1 || groupLinks != 1 {
		t.Fatalf("artwork links: file=%d release=%d release-group=%d", fileLinks, releaseLinks, groupLinks)
	}
}
