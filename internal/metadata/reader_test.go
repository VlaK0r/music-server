package metadata

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

const (
	fixtureRecordingMBID    = "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
	fixtureReleaseTrackMBID = "11111111-1111-4111-8111-111111111111"
	fixtureReleaseMBID      = "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee"
	fixtureReleaseGroupMBID = "dddddddd-dddd-4ddd-8ddd-dddddddddddd"
	fixtureArtistMBIDOne    = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	fixtureArtistMBIDTwo    = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
)

type audioFixture struct {
	extension string
	codecArgs []string
}

func makeAudioFixture(t *testing.T, fixture audioFixture) string {
	t.Helper()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is required to generate real audio-container fixtures")
	}
	path := filepath.Join(t.TempDir(), "fixture"+fixture.extension)
	args := []string{
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "anullsrc=sample_rate=44100:channel_layout=stereo",
		"-t", "0.5", "-map_metadata", "-1",
	}
	args = append(args, fixture.codecArgs...)
	args = append(args, path)
	command := exec.Command(ffmpeg, args...)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg fixture generation failed: %v: %s", err, output)
	}
	if info, err := os.Stat(path); err != nil || info.Size() == 0 {
		t.Fatalf("generated audio fixture is empty or missing: info=%v err=%v", info, err)
	}

	// WriteTags is used only to generate deterministic test fixtures. The
	// production metadata reader and scanner exclusively use ReadTags.
	err = taglib.WriteTags(path, map[string][]string{
		taglib.Title:                     {"Fixture Track"},
		taglib.Artist:                    {"Artist One"},
		taglib.AlbumArtist:               {"Album Artist"},
		taglib.Album:                     {"Fixture Release"},
		taglib.Date:                      {"2024-01-02"},
		taglib.TrackNumber:               {"02/12"},
		taglib.DiscNumber:                {"1/2"},
		taglib.Genre:                     {"Electronic"},
		taglib.MusicBrainzTrackID:        {fixtureRecordingMBID},
		taglib.MusicBrainzReleaseTrackID: {fixtureReleaseTrackMBID},
		taglib.MusicBrainzAlbumID:        {fixtureReleaseMBID},
		taglib.MusicBrainzReleaseGroupID: {fixtureReleaseGroupMBID},
		taglib.MusicBrainzArtistID:       {fixtureArtistMBIDOne, fixtureArtistMBIDTwo},
		"X_TEST_CUSTOM":                  {"unknown value"},
	}, 0)
	if err != nil {
		t.Fatalf("tag real audio fixture with Picard-style tags: %v", err)
	}
	return path
}

func TestReadRealAudioContainersAndPicardIdentifiers(t *testing.T) {
	t.Parallel()
	fixtures := []audioFixture{
		{extension: ".mp3", codecArgs: []string{"-c:a", "libmp3lame", "-b:a", "96k"}},
		{extension: ".flac", codecArgs: []string{"-c:a", "flac"}},
		{extension: ".m4a", codecArgs: []string{"-c:a", "aac", "-b:a", "96k"}},
		{extension: ".ogg", codecArgs: []string{"-c:a", "libvorbis", "-q:a", "1"}},
		{extension: ".opus", codecArgs: []string{"-c:a", "libopus", "-b:a", "32k"}},
		{extension: ".wav", codecArgs: []string{"-c:a", "pcm_s16le"}},
		{extension: ".wv", codecArgs: []string{"-c:a", "wavpack"}},
	}

	for _, fixture := range fixtures {
		fixture := fixture
		t.Run(strings.TrimPrefix(fixture.extension, "."), func(t *testing.T) {
			path := makeAudioFixture(t, fixture)
			file, err := Read(path)
			if err != nil {
				t.Fatalf("Read(%s): %v", fixture.extension, err)
			}
			if file.Properties.Container == "" {
				t.Fatal("TagLib did not identify the audio container")
			}
			if file.Properties.DurationMS <= 0 {
				t.Fatalf("duration_ms=%d, want positive duration", file.Properties.DurationMS)
			}
			if file.Properties.SampleRateHz == 0 || file.Properties.Channels == 0 {
				t.Fatalf("missing technical properties: %+v", file.Properties)
			}
			if file.FirstValue("TITLE") != "Fixture Track" {
				t.Fatalf("title=%q", file.FirstValue("TITLE"))
			}
			if file.Identifiers.RecordingMBID != fixtureRecordingMBID {
				t.Fatalf("Recording MBID=%q", file.Identifiers.RecordingMBID)
			}
			if file.Identifiers.ReleaseTrackMBID != fixtureReleaseTrackMBID {
				t.Fatalf("Release Track MBID=%q", file.Identifiers.ReleaseTrackMBID)
			}
			if file.Identifiers.ReleaseMBID != fixtureReleaseMBID {
				t.Fatalf("Release MBID=%q", file.Identifiers.ReleaseMBID)
			}
			if file.Identifiers.ReleaseGroupMBID != fixtureReleaseGroupMBID {
				t.Fatalf("Release Group MBID=%q", file.Identifiers.ReleaseGroupMBID)
			}
			if len(file.Identifiers.ArtistMBIDs) != 2 {
				t.Fatalf("artist MBIDs=%v, want two values", file.Identifiers.ArtistMBIDs)
			}
			if file.FirstValue("X_TEST_CUSTOM") != "unknown value" {
				t.Fatalf("unknown custom tag was not retained: %+v", file.Values("X_TEST_CUSTOM"))
			}
			if len(file.Tags) == 0 {
				t.Fatal("no source tags were returned")
			}
		})
	}
}

func TestReadPreservesMultiValueAndDuplicateTags(t *testing.T) {
	t.Parallel()
	path := makeAudioFixture(t, audioFixture{
		extension: ".flac",
		codecArgs: []string{"-c:a", "flac"},
	})
	if err := taglib.WriteTags(path, map[string][]string{
		"GENRE":          {"Electronic", "Ambient", "Electronic"},
		"X_CUSTOM_MULTI": {"one", "two", "two"},
	}, 0); err != nil {
		t.Fatal(err)
	}
	file, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := file.Values("GENRE"); len(got) != 3 || got[0] != "Electronic" || got[1] != "Ambient" || got[2] != "Electronic" {
		t.Fatalf("multi-value Genre order/repeats were not preserved: %q", got)
	}
	if got := file.Values("X_CUSTOM_MULTI"); len(got) != 3 || got[0] != "one" || got[1] != "two" || got[2] != "two" {
		t.Fatalf("custom values/order/repeats were not preserved: %q", got)
	}
}

func TestPicardMusicBrainzKeyMapping(t *testing.T) {
	tests := map[string]string{
		"MUSICBRAINZ_TRACKID":        "musicbrainz_recordingid",
		"MUSICBRAINZ_RELEASETRACKID": "musicbrainz_trackid",
		"MUSICBRAINZ_ALBUMID":        "musicbrainz_albumid",
		"MUSICBRAINZ_RELEASEGROUPID": "musicbrainz_releasegroupid",
		"MUSICBRAINZ_ARTISTID":       "musicbrainz_artistid",
		"MUSICBRAINZ_ALBUMARTISTID":  "musicbrainz_albumartistid",
		"MUSICBRAINZ_WORKID":         "musicbrainz_workid",
		"MY_CUSTOM_RATING":           "my_custom_rating",
	}
	for source, want := range tests {
		if got := PicardCanonicalName(source); got != want {
			t.Errorf("PicardCanonicalName(%q)=%q, want %q", source, got, want)
		}
	}
}

func TestInvalidMBIDIsRetainedButNotLinked(t *testing.T) {
	t.Parallel()
	path := makeAudioFixture(t, audioFixture{
		extension: ".flac",
		codecArgs: []string{"-c:a", "flac"},
	})
	if err := taglib.WriteTags(path, map[string][]string{
		taglib.MusicBrainzTrackID: {"not-a-uuid"},
	}, 0); err != nil {
		t.Fatal(err)
	}
	file, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if file.Identifiers.RecordingMBID != "" {
		t.Fatalf("invalid Recording MBID was accepted: %q", file.Identifiers.RecordingMBID)
	}
	if file.FirstValue("MUSICBRAINZ_TRACKID") != "not-a-uuid" {
		t.Fatal("invalid source value was not retained")
	}
}
