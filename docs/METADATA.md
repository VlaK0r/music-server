# Audio Metadata and MusicBrainz Compatibility

**Document version:** 0.1  
**Compatibility target:** MusicBrainz Picard tagging conventions

## 1. Principles

- Read tags; do not modify source audio files in MVP.
- Treat MusicBrainz Picard as a major compatibility reference, not the only supported tag editor.
- Normalize common properties for browsing while retaining unknown textual tags.
- Preserve multi-valued fields and their ordering.
- Keep the original format-specific tag name alongside any canonical name.
- Distinguish text tags, technical audio properties, and artwork.

"Full compatibility" is a testable goal across defined formats and tag mappings; it must not be claimed merely because a few common fields are parsed.

## 2. Canonical properties

The catalogue should understand, where present:

### Track and release display

- `title`, `subtitle`, `titlesort`
- `artist`, `artists`, `artistsort`
- `album`, `albumsort`
- `albumartist`, `albumartists`, `albumartistsort`
- `tracknumber`, `totaltracks`
- `discnumber`, `totaldiscs`
- `date`, `originaldate`, `originalyear`
- `genre` (multi-valued)
- `compilation`, `comment`, `grouping`

### Release and label information

- `releasetype`, `releasestatus`, `releasecountry`
- `label`, `media`, `discsubtitle`
- `barcode`, `catalognumber`, `asin`, `isrc)

### Credits and descriptive fields

- `composer`, `composersort`, `lyricist`, `arranger`
- `conductor`, `producer`, `engineer`, `mixer`, `remixer`
- `performer` and supported role-specific performer fields
- `language`, `mood`, `bpm`, `key`, `lyrics`, `website`

The parser must not assume these properties exist in every format. Some fields are represented by multiple values or format-specific frames.

## 3. MusicBrainz identifiers

Recognize and retain MusicBrainz identifiers when present, including:

- `musicbrainz_artistid`
- `musicbrainz_albumartistid`
- `musicbrainz_albumid` (Release MBID in Picard's mapping)
- `musicbrainz_releasegroupid`
- `musicbrainz_recordingid`
- `musicbrainz_trackid`
- `musicbrainz_releasetrackid`
- `musicbrainz_workid`
- `musicbrainz_discid`
- `musicbrainz_originalalbumid`
- `musicbrainz_originalartistid`

If Picard or a format supplies additional MusicBrainz fields, retain them in the generic tag collection even before dedicated application support exists.

Do not conflate:

- Recording: a specific recording of audio.
- Track: a track entry on a particular release.
- Release: a particular issue/edition of an album.
- Release Group: the broader grouping of releases.

MBIDs are external identity references. Local database IDs remain separate.

## 4. Tag storage model

A tag table must support multiple values and preserve source details. A conceptual record includes:

- local track ID
- source format
- source tag/frame/atom name
- canonical tag name, nullable when unknown
- textual value
- value ordinal
- optional language/description where relevant

Do not flatten multiple artists, genres, or identifiers into comma-separated strings.

Artwork is stored separately with its source (embedded or sidecar), MIME type, dimensions when known, and cache path.

Technical properties such as codec, duration, sample rate, channel count, and bit depth are not ordinary text tags and should be stored separately.

## 5. Format coverage

Initial read support should target:

- MP3: ID3v2.3 and ID3v2.4, with safe handling of common ID3v1 data
- FLAC: Vorbis Comments and embedded pictures
- Ogg Vorbis: Vorbis Comments
- Opus: Vorbis Comments
- M4A/MP4: supported metadata atoms
- APEv2: common text items
- WAV: supported RIFF INFO and ID3 metadata where present

The same logical property may have different physical representations, e.g. ID3 frames, Vorbis comments, MP4 atoms, or APE items. Format adapters must map them to canonical names without losing the source name.

Exact format coverage must be verified with fixture files created by Picard and other common tag editors. Unsupported frames must not crash or abort the whole library scan.

## 6. ReplayGain

Recognize available ReplayGain values, including track and album gain and peak values, in the formats supported by the metadata readers.

Keep stored values separate from the playback policy. The Android client is responsible for applying the selected normalization mode.

## 7. Metadata fixture suite

Create test fixtures covering:

- Multiple artists and album artists
- Multi-disc releases
- Multiple genres
- Recording, track, release, and release-group MBIDs
- Original release date and release date
- Composer and performer credits
- ReplayGain track and album values
- Embedded cover art
- Unknown custom text tags
- At least one representative file per supported container/tag format

Fixtures should be generated or tagged with MusicBrainz Picard where practical. Tests must assert normalized values and retained source tag values.
