# Audio Metadata and MusicBrainz Compatibility

**Document version:** 0.4  
**Compatibility target:** MusicBrainz Picard 3.x tagging conventions

## 1. Principles

- Read tags; do not modify source audio files in the MVP.
- Treat MusicBrainz Picard as a major compatibility reference, not the only supported tag editor.
- Normalize common properties for browsing while retaining unknown textual tags.
- Preserve multi-valued fields and their ordering.
- Keep the original format-specific tag/frame/atom name alongside any canonical name.
- Distinguish text tags, technical audio properties, and artwork.
- Store tags per physical file: two files representing the same Recording may have different tags.

"Full compatibility" is a testable goal across defined formats and tag mappings; it must not be claimed merely because a few common fields are parsed.

See [DATA_MODEL.md](DATA_MODEL.md) for the relational storage model.

## 2. Canonical properties

The catalogue should understand, where present:

### Track and release display

- `title`, `subtitle`, `titlesort`
- `artist`, `artists`, `artistsort`
- `album`, `albumsort`
- `albumartist`, `albumartists`, `albumartistsort`
- `tracknumber`, `totaltracks`
- `discnumber`, `totaldiscs`, `discsubtitle`
- `date`, `originaldate`, `originalyear`
- `genre` (multi-valued)
- `compilation`, `comment`, `grouping`

### Release and label information

- `releasetype`, `releasestatus`, `releasecountry`
- `label`, `media`
- `barcode`, `catalognumber`, `asin`
- `isrc` (may contain multiple values)

### Credits and descriptive fields

- `composer`, `composersort`, `lyricist`, `arranger`
- `conductor`, `producer`, `engineer`, `mixer`, `remixer`
- `performer:instrument` and other supported role-specific performer fields
- `language`, `mood`, `bpm`, `key`, `lyrics`, `website`
- Other Picard basic and plugin/script-created textual tags

The parser must not assume these properties exist in every format. Some fields are represented by multiple values or format-specific frames. Picard's basic tags distinguish automatically populated MusicBrainz data from tags supplied by plugins or scripts.

## 3. MusicBrainz identifiers

Recognize and retain the following Picard canonical tag names where present:

- `musicbrainz_artistid` — multi-value track artist MBIDs
- `musicbrainz_albumartistid` — multi-value release artist MBIDs
- `musicbrainz_albumid` — Release MBID
- `musicbrainz_releasegroupid` — Release Group MBID
- `musicbrainz_recordingid` — Recording MBID
- `musicbrainz_trackid` — Release Track MBID
- `musicbrainz_workid` — Work MBID
- `musicbrainz_discid` — Disc ID
- `musicbrainz_originalalbumid` — original Release MBID
- `musicbrainz_originalartistid` — multi-value original track artist MBIDs
- `musicbrainz_trmid` — deprecated legacy identifier; retain as a raw tag if present

### Important naming distinction

Picard's internal/canonical name and the physical tag key can differ by format.

| Picard canonical name | Meaning | Example physical key |
|---|---|---|
| `musicbrainz_recordingid` | Recording MBID | Vorbis: `MUSICBRAINZ_TRACKID`; ID3: MusicBrainz UFID |
| `musicbrainz_trackid` | Release Track MBID | Vorbis: `MUSICBRAINZ_RELEASETRACKID`; ID3: `TXXX:MusicBrainz Release Track Id`; APEv2: `musicbrainz_releasetrackid` |
| `musicbrainz_albumid` | Release MBID | Vorbis: `MUSICBRAINZ_ALBUMID` |
| `musicbrainz_releasegroupid` | Release Group MBID | Vorbis: `MUSICBRAINZ_RELEASEGROUPID` |

In particular, the physical Vorbis key `MUSICBRAINZ_TRACKID` maps to the Picard canonical `musicbrainz_recordingid`, not to `musicbrainz_trackid`. The latter maps to the release-track key `MUSICBRAINZ_RELEASETRACKID`.

The parser must use the format adapter and Picard mapping rather than infer the entity type from a raw key name alone.

### MBID storage

MusicBrainz IDs are UUID-based external identifiers. Accept valid hyphenated UUID and compact 32-hex representations when encountered. Normalize valid values for internal matching, while retaining the exact original tag text and source tag name. Invalid values remain visible as raw tags and must not be treated as verified identifiers.

Never use an MBID as the local primary key. Local IDs remain stable if an external entity is merged or an identifier later changes.

## 4. Tag storage model

Each tag value is stored as a separate record associated with one physical audio file. A conceptual record includes:

- local audio file ID
- source format
- original source tag/frame/atom name
- canonical Picard-style name, nullable when unknown
- textual value
- value ordinal
- optional description and language where applicable

Rules:

- Do not concatenate multi-value tags into comma-separated strings.
- Preserve repeated values and their order.
- Do not split artist display strings on commas, ampersands, or "feat." and treat the result as authoritative artist entities.
- Where ordered artist names and artist MBIDs are available as corresponding multi-value tags, align them by their stored value order.
- Preserve unknown textual tags.
- Preserve multiple source frames even when they map to the same canonical property.
- Do not claim unsupported binary frames have been retained as text. The untouched original audio file remains the authoritative source for data the parser cannot interpret.

Artwork is stored separately with its source (embedded or sidecar), MIME type, dimensions when known, and cache path.

Technical properties such as container, codec, duration, bitrate, sample rate, channel count, and bit depth are not ordinary text tags and should be stored separately.

## 5. Format coverage

Initial read support should target:

- MP3: ID3v2.3 and ID3v2.4, with safe handling of common ID3v1 data
- FLAC: Vorbis Comments and embedded pictures
- Ogg Vorbis: Vorbis Comments
- Opus: Vorbis Comments
- M4A/MP4: supported metadata atoms
- APEv2: common text items
- WavPack: audio properties and APEv2 text tags
- WAV: supported RIFF INFO and ID3 metadata where present

The same logical property may have different physical representations, e.g. ID3 frames, Vorbis comments, MP4 atoms, or APE items. Format adapters must map them to canonical names without losing the source name.

Exact format coverage must be verified with fixture files created by Picard and other common tag editors. Unsupported frames must not crash or abort the whole library scan.

## 6. Implemented reader

The current Go implementation uses the pure-Go/WASM wrapper `go.senan.xyz/taglib` (TagLib 2.1.1). It calls only the read APIs: `ReadTags`, `ReadProperties`, and `ReadImageOptions`. Source audio files are never opened through a write API by the production scanner.

TagLib maps supported native metadata into a multi-value key/value map. The server stores every returned value with its order and source key, and applies the Picard MusicBrainz distinction above before linking catalogue entities.

CI creates short, real audio-container fixtures with FFmpeg and adds Picard-style tags to MP3, FLAC, M4A/AAC, Ogg Vorbis, Opus, WAV, and WavPack files. This is a deterministic integration suite, not a claim that every optional ID3 frame, MP4 atom, APE item, or plugin-specific field has been exhaustively verified.

Embedded images are read separately from text tags, validated as supported images, and stored in a content-addressed artwork cache. Image metadata and associations are stored in the artwork tables; binary artwork is not inserted into `file_tags`.

## 7. ReplayGain

Recognize available ReplayGain values, including track and album gain and peak values, in the formats supported by the metadata readers.

Keep stored values separate from the playback policy. The Android client is responsible for applying the selected normalization mode.

## 8. Metadata fixture suite

Create test fixtures covering:

- Multiple track artists and release artists with matching ordered MBID lists
- Multiple artists and join phrases
- Multi-disc releases
- Multiple genres
- Recording, Release Track, Release, Release Group, Artist, and Work MBIDs
- Original release date and release date
- Composer, conductor, and performer credits
- ReplayGain track and album values
- Embedded cover art
- Unknown custom text tags and repeated values
- Real generated test files for MP3, FLAC, M4A, Ogg Vorbis, Opus, WAV, and WavPack; additional Picard-authored fixtures remain a separate validation task
- Both hyphenated and compact MBID values where valid

Fixtures should be generated or tagged with MusicBrainz Picard 3.x where practical. Tests must assert normalized values, correct MusicBrainz entity mapping, and retained source tag values.

## 9. Reference documentation

- [Picard basic tags](https://picard-docs.musicbrainz.org/en/latest/variables/tags_basic.html)
- [Picard tag mapping](https://picard-docs.musicbrainz.org/en/latest/appendices/tag_mapping.html)
- [MusicBrainz Identifier](https://musicbrainz.org/doc/MusicBrainz_Identifier)
- [MusicBrainz Recording](https://musicbrainz.org/doc/Recording)
- [MusicBrainz Release](https://musicbrainz.org/doc/Release)
- [MusicBrainz Release Group](https://musicbrainz.org/doc/Release_Group)
