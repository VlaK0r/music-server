package metadata

import (
	"bytes"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"path/filepath"
	"sort"
	"strings"

	"github.com/VlaK0r/music-server/internal/catalog"
	"go.senan.xyz/taglib"
)

const (
	maxEmbeddedArtworkBytes = 32 << 20
	maxEmbeddedArtworkCount = 8
)

type Tag struct {
	SourceName    string
	CanonicalName string
	Value         string
	ValueIndex    int
}

type Properties struct {
	Container     string
	Codec         string
	DurationMS    int64
	BitrateBPS    int64
	SampleRateHz  int64
	Channels      int64
	BitsPerSample int64
}

type Artwork struct {
	Index       int
	Type        string
	Description string
	MIMEType    string
	Width       int
	Height      int
	Data        []byte
}

type Identifiers struct {
	RecordingMBID    string
	ReleaseTrackMBID string
	ReleaseMBID      string
	ReleaseGroupMBID string
	WorkMBID         string
	ArtistMBIDs      []string
	AlbumArtistMBIDs []string
}

type File struct {
	Properties          Properties
	Identifiers         Identifiers
	Tags                []Tag
	Artwork             []Artwork
	HasEmbeddedArtwork  bool
}

func Read(path string) (File, error) { return read(path, true) }

// ReadWithoutArtwork reads tags and audio properties without copying embedded image data.
// The scanner uses this on every track and extracts artwork only when needed.
func ReadWithoutArtwork(path string) (File, error) { return read(path, false) }

// ReadEmbeddedArtwork extracts embedded images after the scanner has determined
// that the corresponding release or album does not already have artwork.
func ReadEmbeddedArtwork(path string) ([]Artwork, error) {
	absolutePath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve audio file path: %w", err)
	}
	rawProperties, err := taglib.ReadProperties(absolutePath)
	if err != nil {
		return nil, fmt.Errorf("read audio properties for artwork: %w", err)
	}
	return readEmbeddedArtwork(absolutePath, rawProperties.Images), nil
}

func read(path string, includeArtwork bool) (File, error) {
	absolutePath, err := filepath.Abs(path)
	if err != nil {
		return File{}, fmt.Errorf("resolve audio file path: %w", err)
	}

	rawTags, err := taglib.ReadTags(absolutePath)
	if err != nil {
		return File{}, fmt.Errorf("read audio tags: %w", err)
	}
	rawProperties, err := taglib.ReadProperties(absolutePath)
	if err != nil {
		return File{}, fmt.Errorf("read audio properties: %w", err)
	}

	container := strings.ToLower(strings.TrimSpace(rawProperties.Format))
	codec := strings.ToLower(strings.TrimSpace(rawProperties.InnerCodec))
	if codec == "" {
		codec = container
	}

	result := File{
		HasEmbeddedArtwork: len(rawProperties.Images) > 0,
		Properties: Properties{
			Container:     container,
			Codec:         codec,
			DurationMS:    rawProperties.Length.Milliseconds(),
			BitrateBPS:    int64(rawProperties.BitRate) * 1000,
			SampleRateHz:  int64(rawProperties.SampleRate),
			Channels:      int64(rawProperties.Channels),
			BitsPerSample: int64(rawProperties.BitDepth),
		},
	}

	keys := make([]string, 0, len(rawTags))
	for key := range rawTags {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		values := rawTags[key]
		for index, value := range values {
			result.Tags = append(result.Tags, Tag{
				SourceName:    key,
				CanonicalName: PicardCanonicalName(key),
				Value:         value,
				ValueIndex:    index,
			})
		}
	}

	result.Identifiers = Identifiers{
		RecordingMBID:    firstValidMBID(rawTags["MUSICBRAINZ_TRACKID"]),
		ReleaseTrackMBID: firstValidMBID(rawTags["MUSICBRAINZ_RELEASETRACKID"]),
		ReleaseMBID:      firstValidMBID(rawTags["MUSICBRAINZ_ALBUMID"]),
		ReleaseGroupMBID: firstValidMBID(rawTags["MUSICBRAINZ_RELEASEGROUPID"]),
		WorkMBID:         firstValidMBID(rawTags["MUSICBRAINZ_WORKID"]),
		ArtistMBIDs:      orderedMBIDs(rawTags["MUSICBRAINZ_ARTISTID"]),
		AlbumArtistMBIDs: orderedMBIDs(rawTags["MUSICBRAINZ_ALBUMARTISTID"]),
	}
	if includeArtwork {
		result.Artwork = readEmbeddedArtwork(absolutePath, rawProperties.Images)
	}
	return result, nil
}

func readEmbeddedArtwork(path string, descriptions []taglib.ImageDesc) []Artwork {
	count := len(descriptions)
	if count > maxEmbeddedArtworkCount {
		count = maxEmbeddedArtworkCount
	}
	images := make([]Artwork, 0, count)
	for index := 0; index < count; index++ {
		data, err := taglib.ReadImageOptions(path, index)
		if err != nil || len(data) == 0 || len(data) > maxEmbeddedArtworkBytes {
			continue
		}
		config, format, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || config.Width < 1 || config.Height < 1 {
			continue
		}
		desc := descriptions[index]
		mimeType := strings.TrimSpace(desc.MIMEType)
		if mimeType == "" {
			switch strings.ToLower(format) {
			case "jpeg":
				mimeType = "image/jpeg"
			case "png":
				mimeType = "image/png"
			default:
				continue
			}
		}
		images = append(images, Artwork{
			Index:       index,
			Type:        desc.Type,
			Description: desc.Description,
			MIMEType:    mimeType,
			Width:       config.Width,
			Height:      config.Height,
			Data:        data,
		})
	}
	return images
}

func PicardCanonicalName(sourceName string) string {
	key := strings.ToUpper(strings.TrimSpace(sourceName))
	switch key {
	case "MUSICBRAINZ_TRACKID":
		return "musicbrainz_recordingid"
	case "MUSICBRAINZ_RELEASETRACKID":
		return "musicbrainz_trackid"
	case "MUSICBRAINZ_ALBUMID":
		return "musicbrainz_albumid"
	case "MUSICBRAINZ_RELEASEGROUPID":
		return "musicbrainz_releasegroupid"
	case "MUSICBRAINZ_ARTISTID":
		return "musicbrainz_artistid"
	case "MUSICBRAINZ_ALBUMARTISTID":
		return "musicbrainz_albumartistid"
	case "MUSICBRAINZ_WORKID":
		return "musicbrainz_workid"
	case "MUSICBRAINZ_ORIGINALALBUMID":
		return "musicbrainz_originalalbumid"
	case "MUSICBRAINZ_ORIGINALARTISTID":
		return "musicbrainz_originalartistid"
	default:
		return strings.ToLower(key)
	}
}

func firstValidMBID(values []string) string {
	for _, value := range values {
		normalized, err := catalog.NormalizeMBID(value)
		if err == nil {
			return normalized
		}
	}
	return ""
}

// orderedMBIDs keeps positional placeholders. Artist names and MBIDs are
// parallel multi-value properties; dropping an invalid ID would shift every
// subsequent name onto the wrong external entity.
func orderedMBIDs(values []string) []string {
	result := make([]string, len(values))
	for index, value := range values {
		normalized, err := catalog.NormalizeMBID(value)
		if err == nil {
			result[index] = normalized
		}
	}
	return result
}

func (f File) FirstValue(sourceName string) string {
	key := strings.ToUpper(strings.TrimSpace(sourceName))
	for _, item := range f.Tags {
		if item.SourceName == key {
			return item.Value
		}
	}
	return ""
}

func (f File) Values(sourceName string) []string {
	key := strings.ToUpper(strings.TrimSpace(sourceName))
	values := make([]string, 0)
	for _, item := range f.Tags {
		if item.SourceName == key {
			values = append(values, item.Value)
		}
	}
	return values
}
