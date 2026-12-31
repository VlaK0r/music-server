package metadata

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"path/filepath"
	"testing"

	"go.senan.xyz/taglib"
)

func TestReadEmbeddedArtwork(t *testing.T) {
	t.Parallel()
	path := makeAudioFixture(t, audioFixture{extension: ".flac", codecArgs: []string{"-c:a", "flac"}})
	cover := image.NewRGBA(image.Rect(0, 0, 24, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 24; x++ {
			cover.Set(x, y, color.RGBA{R: uint8(x * 8), G: uint8(y * 12), B: 80, A: 255})
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, cover); err != nil {
		t.Fatal(err)
	}
	if err := taglib.WriteImage(filepath.Clean(path), encoded.Bytes()); err != nil {
		t.Fatalf("write fixture cover: %v", err)
	}
	file, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Artwork) != 1 {
		t.Fatalf("artwork count=%d, want 1", len(file.Artwork))
	}
	artwork := file.Artwork[0]
	if artwork.MIMEType != "image/png" || artwork.Width != 24 || artwork.Height != 16 {
		t.Fatalf("unexpected artwork metadata: %+v", artwork)
	}
	if len(artwork.Data) == 0 || artwork.Type == "" {
		t.Fatalf("embedded artwork bytes/type missing: %+v", artwork)
	}
}
