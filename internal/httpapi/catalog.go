package httpapi

import (
	"database/sql"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

const catalogDefaultLimit = 50
const catalogMaxLimit = 200

type catalogPageInfo struct {
	Limit   int   `json:"limit"`
	Offset  int   `json:"offset"`
	Total   int64 `json:"total"`
	HasMore bool  `json:"has_more"`
}
type catalogPage[T any] struct {
	Items []T             `json:"items"`
	Page  catalogPageInfo `json:"page"`
}
type catalogArtist struct {
	ID             string  `json:"id"`
	MBID           *string `json:"musicbrainz_artist_mbid"`
	Name           string  `json:"name"`
	SortName       *string `json:"sort_name"`
	Disambiguation *string `json:"disambiguation"`
	ArtistType     *string `json:"artist_type"`
}
type catalogCreditPart struct {
	Position     int     `json:"position"`
	ArtistID     *string `json:"artist_id"`
	CreditedName string  `json:"credited_name"`
	JoinPhrase   string  `json:"join_phrase"`
}
type catalogCredit struct {
	DisplayName string              `json:"display_name"`
	SortName    *string             `json:"sort_name"`
	Parts       []catalogCreditPart `json:"parts"`
}
type catalogAlbumGroup struct {
	ID             string         `json:"id"`
	MBID           *string        `json:"musicbrainz_releasegroup_mbid"`
	Title          string         `json:"title"`
	ArtistCredit   *catalogCredit `json:"artist_credit"`
	PrimaryType    *string        `json:"primary_type"`
	SecondaryTypes []string       `json:"secondary_types"`
	IdentityStatus string         `json:"identity_status"`
	Disambiguation *string        `json:"disambiguation"`
	ReleaseCount   int            `json:"release_count"`
	ArtworkURL     *string        `json:"artwork_url"`
}
type catalogRelease struct {
	ID             string         `json:"id"`
	AlbumGroupID   string         `json:"album_group_id"`
	MBID           *string        `json:"musicbrainz_release_mbid"`
	Title          string         `json:"title"`
	ArtistCredit   *catalogCredit `json:"artist_credit"`
	ReleaseDate    *string        `json:"release_date_text"`
	CountryCode    *string        `json:"country_code"`
	Status         *string        `json:"status"`
	Barcode        *string        `json:"barcode"`
	Packaging      *string        `json:"packaging"`
	Disambiguation *string        `json:"disambiguation"`
	IdentityStatus string         `json:"identity_status"`
	ArtworkURL     *string        `json:"artwork_url"`
}
type catalogTrack struct {
	ID           string         `json:"id"`
	MediumID     string         `json:"medium_id"`
	Position     int            `json:"position"`
	MBID         *string        `json:"musicbrainz_release_track_mbid"`
	TrackNumber  string         `json:"track_number_text"`
	Title        string         `json:"title"`
	LengthMS     *int64         `json:"length_ms"`
	ArtistCredit *catalogCredit `json:"artist_credit"`
	Recording    any            `json:"recording"`
	FileCount    int            `json:"file_count"`
}
type catalogFile struct {
	ID             string  `json:"id"`
	FileName       string  `json:"file_name"`
	FileSize       int64   `json:"file_size_bytes"`
	Container      *string `json:"container_format"`
	Codec          *string `json:"audio_codec"`
	DurationMS     *int64  `json:"duration_ms"`
	BitrateBPS     *int64  `json:"bitrate_bps"`
	SampleRateHz   *int64  `json:"sample_rate_hz"`
	Channels       *int64  `json:"channels"`
	BitsPerSample  *int64  `json:"bits_per_sample"`
	RecordingID    *string `json:"recording_id"`
	ReleaseTrackID *string `json:"release_track_id"`
	ScanStatus     string  `json:"scan_status"`
	StreamURL      string  `json:"stream_url"`
}
type catalogFileTag struct {
	SourceFormat  string  `json:"source_format"`
	SourceTagName string  `json:"source_tag_name"`
	CanonicalName *string `json:"canonical_name"`
	ValueText     string  `json:"value_text"`
	ValueIndex    int     `json:"value_index"`
	Description   *string `json:"description"`
	Language      *string `json:"language"`
}
type catalogGenre struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type catalogSearchResult struct {
	ResourceType string  `json:"resource_type"`
	ID           string  `json:"id"`
	Title        string  `json:"title"`
	Subtitle     *string `json:"subtitle"`
	ArtworkURL   *string `json:"artwork_url"`
}
type catalogRandomItem struct {
	Track catalogTrack `json:"track"`
	File  catalogFile  `json:"file"`
}
type catalogLibrary struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func catalogPageArgs(w http.ResponseWriter, r *http.Request) (int, int, bool) {
	limit, offset := catalogDefaultLimit, 0
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil || n < 1 || n > catalogMaxLimit {
			writeAPIError(w, 400, "invalid_parameter", "limit must be between 1 and 200")
			return 0, 0, false
		}
		limit = n
	}
	if raw := r.URL.Query().Get("offset"); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil || n < 0 || n > 1_000_000_000 {
			writeAPIError(w, 400, "invalid_parameter", "offset must be a non-negative integer")
			return 0, 0, false
		}
		offset = n
	}
	return limit, offset, true
}
func catalogPageResult(limit, offset int, total int64) catalogPageInfo {
	return catalogPageInfo{Limit: limit, Offset: offset, Total: total, HasMore: int64(offset+limit) < total}
}
func catalogPtrString(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	s := v.String
	return &s
}
func catalogPtrInt(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	n := v.Int64
	return &n
}
func catalogLike(v string) string {
	v = strings.ReplaceAll(v, "\\", "\\\\")
	v = strings.ReplaceAll(v, "%", "\\%")
	v = strings.ReplaceAll(v, "_", "\\_")
	return "%" + v + "%"
}

// Catalogue visibility checks are deliberately expressed as nested EXISTS
// queries. Flat multi-table joins let SQLite start from every indexed audio
// file for each outer album/artist row, which becomes prohibitively expensive
// for large libraries. Nested EXISTS keeps each lookup anchored to the
// currently examined catalogue entity and lets SQLite use the foreign-key
// indexes along the release -> medium -> track -> file path.
func catalogVisibleLibrary(alias string) string {
	return "EXISTS (SELECT 1 FROM libraries l WHERE l.id=" + alias + ".library_id AND (l.owner_user_id=? OR EXISTS (SELECT 1 FROM library_access la WHERE la.library_id=l.id AND la.user_id=?)))"
}
func catalogVisibleFile(alias string) string {
	return "EXISTS (SELECT 1 FROM library_roots lr WHERE lr.id=" + alias + ".library_root_id AND " + catalogVisibleLibrary("lr") + ")"
}
func catalogVisibleTrack(alias string) string {
	return "EXISTS (SELECT 1 FROM audio_files af WHERE af.release_track_id=" + alias + ".id AND af.scan_status='indexed' AND " + catalogVisibleFile("af") + ")"
}
func catalogVisibleRelease(alias string) string {
	return "EXISTS (SELECT 1 FROM release_media rm WHERE rm.release_id=" + alias + ".id AND EXISTS (SELECT 1 FROM release_tracks rt WHERE rt.medium_id=rm.id AND " + catalogVisibleTrack("rt") + "))"
}
func catalogVisibleGroup(alias string) string {
	return "EXISTS (SELECT 1 FROM releases rel WHERE rel.release_group_id=" + alias + ".id AND " + catalogVisibleRelease("rel") + ")"
}
func catalogAlbumGroupArtworkURLExpression(alias string) string {
	return "CASE WHEN " +
		"EXISTS (SELECT 1 FROM release_group_artwork rga JOIN artwork_assets a ON a.id=rga.artwork_id WHERE rga.release_group_id=" + alias + ".id) OR " +
		"EXISTS (SELECT 1 FROM releases rel JOIN release_artwork ra ON ra.release_id=rel.id JOIN artwork_assets a ON a.id=ra.artwork_id WHERE rel.release_group_id=" + alias + ".id AND " + catalogVisibleRelease("rel") + ") OR " +
		"EXISTS (SELECT 1 FROM releases rel JOIN release_media rm ON rm.release_id=rel.id JOIN release_tracks rt ON rt.medium_id=rm.id JOIN audio_files af ON af.release_track_id=rt.id AND af.scan_status='indexed' JOIN audio_file_artwork faa ON faa.audio_file_id=af.id JOIN artwork_assets a ON a.id=faa.artwork_id WHERE rel.release_group_id=" + alias + ".id AND " + catalogVisibleFile("af") + ") " +
		"THEN '/api/v1/album-groups/' || " + alias + ".id || '/artwork' ELSE NULL END"
}

func catalogReleaseArtworkURLExpression(alias string) string {
	return "CASE WHEN " +
		"EXISTS (SELECT 1 FROM release_artwork ra JOIN artwork_assets a ON a.id=ra.artwork_id WHERE ra.release_id=" + alias + ".id) OR " +
		"EXISTS (SELECT 1 FROM release_group_artwork rga JOIN artwork_assets a ON a.id=rga.artwork_id WHERE rga.release_group_id=" + alias + ".release_group_id) OR " +
		"EXISTS (SELECT 1 FROM release_media rm JOIN release_tracks rt ON rt.medium_id=rm.id JOIN audio_files af ON af.release_track_id=rt.id AND af.scan_status='indexed' JOIN audio_file_artwork faa ON faa.audio_file_id=af.id JOIN artwork_assets a ON a.id=faa.artwork_id WHERE rm.release_id=" + alias + ".id AND " + catalogVisibleFile("af") + ") " +
		"THEN '/api/v1/releases/' || " + alias + ".id || '/artwork' ELSE NULL END"
}

func catalogVisibleArtist(alias string) string {
	return "EXISTS (SELECT 1 FROM artist_credit_parts p WHERE p.artist_id=" + alias + ".id AND (" +
		"EXISTS (SELECT 1 FROM recordings rec WHERE rec.artist_credit_id=p.artist_credit_id AND EXISTS (SELECT 1 FROM audio_files af WHERE af.recording_id=rec.id AND af.scan_status='indexed' AND " + catalogVisibleFile("af") + ")) OR " +
		"EXISTS (SELECT 1 FROM release_tracks rt WHERE rt.artist_credit_id=p.artist_credit_id AND " + catalogVisibleTrack("rt") + ") OR " +
		"EXISTS (SELECT 1 FROM releases rel WHERE rel.artist_credit_id=p.artist_credit_id AND " + catalogVisibleRelease("rel") + ") OR " +
		"EXISTS (SELECT 1 FROM release_groups rg WHERE rg.artist_credit_id=p.artist_credit_id AND " + catalogVisibleGroup("rg") + ")))"
}
func catalogUsers(args []any, userID string, n int) []any {
	for i := 0; i < n; i++ {
		args = append(args, userID, userID)
	}
	return args
}
func catalogSort(w http.ResponseWriter, r *http.Request, allowed []string, def string) (string, string, bool) {
	s := r.URL.Query().Get("sort")
	if s == "" {
		s = def
	}
	valid := false
	for _, a := range allowed {
		if s == a {
			valid = true
			break
		}
	}
	if !valid {
		writeAPIError(w, 400, "invalid_parameter", "Unsupported sort field")
		return "", "", false
	}
	o := strings.ToLower(r.URL.Query().Get("order"))
	if o == "" {
		o = "asc"
	}
	if o != "asc" && o != "desc" {
		writeAPIError(w, 400, "invalid_parameter", "order must be asc or desc")
		return "", "", false
	}
	return s, o, true
}
func (h *Handler) catalogAuth(w http.ResponseWriter, r *http.Request) (authenticatedSession, bool) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return authenticatedSession{}, false
	}
	return h.authenticateRequest(w, r)
}
func (h *Handler) catalogCount(r *http.Request, query string, args ...any) (int64, error) {
	var n int64
	err := h.db.QueryRowContext(r.Context(), query, args...).Scan(&n)
	return n, err
}
func (h *Handler) catalogCredit(r *http.Request, id sql.NullString) (*catalogCredit, error) {
	if !id.Valid || id.String == "" {
		return nil, nil
	}
	var c catalogCredit
	var sort sql.NullString
	if err := h.db.QueryRowContext(r.Context(), "SELECT display_name,sort_name FROM artist_credits WHERE id=?", id.String).Scan(&c.DisplayName, &sort); err != nil {
		return nil, err
	}
	c.SortName = catalogPtrString(sort)
	c.Parts = make([]catalogCreditPart, 0)
	rows, err := h.db.QueryContext(r.Context(), "SELECT position,artist_id,credited_name,join_phrase FROM artist_credit_parts WHERE artist_credit_id=? ORDER BY position", id.String)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p catalogCreditPart
		var aid sql.NullString
		if err := rows.Scan(&p.Position, &aid, &p.CreditedName, &p.JoinPhrase); err != nil {
			return nil, err
		}
		p.ArtistID = catalogPtrString(aid)
		c.Parts = append(c.Parts, p)
	}
	return &c, rows.Err()
}
func (h *Handler) catalogFile(r *http.Request, id, userID string) (catalogFile, error) {
	var f catalogFile
	var cont, codec, rec, track sql.NullString
	var dur, br, sr, ch, bits sql.NullInt64
	err := h.db.QueryRowContext(r.Context(), "SELECT id,file_name,file_size_bytes,container_format,audio_codec,duration_ms,bitrate_bps,sample_rate_hz,channels,bits_per_sample,recording_id,release_track_id,scan_status FROM audio_files af WHERE id=? AND scan_status='indexed' AND "+catalogVisibleFile("af"), id, userID, userID).Scan(&f.ID, &f.FileName, &f.FileSize, &cont, &codec, &dur, &br, &sr, &ch, &bits, &rec, &track, &f.ScanStatus)
	if err != nil {
		return f, err
	}
	f.Container = catalogPtrString(cont)
	f.Codec = catalogPtrString(codec)
	f.DurationMS = catalogPtrInt(dur)
	f.BitrateBPS = catalogPtrInt(br)
	f.SampleRateHz = catalogPtrInt(sr)
	f.Channels = catalogPtrInt(ch)
	f.BitsPerSample = catalogPtrInt(bits)
	f.RecordingID = catalogPtrString(rec)
	f.ReleaseTrackID = catalogPtrString(track)
	f.StreamURL = "/api/v1/files/" + f.ID + "/stream"
	return f, nil
}
func (h *Handler) catalogTrack(r *http.Request, id, userID string) (catalogTrack, error) {
	var t catalogTrack
	var mbid, credit, recording sql.NullString
	var duration sql.NullInt64
	err := h.db.QueryRowContext(r.Context(), "SELECT rt.id,rt.medium_id,rt.position,rt.musicbrainz_release_track_mbid,rt.track_number_text,rt.title,rt.length_ms,rt.artist_credit_id,rt.recording_id,(SELECT COUNT(*) FROM audio_files af WHERE af.release_track_id=rt.id AND af.scan_status='indexed' AND "+catalogVisibleFile("af")+") FROM release_tracks rt WHERE rt.id=? AND "+catalogVisibleTrack("rt"), userID, userID, id, userID, userID).Scan(&t.ID, &t.MediumID, &t.Position, &mbid, &t.TrackNumber, &t.Title, &duration, &credit, &recording, &t.FileCount)
	if err != nil {
		return t, err
	}
	t.MBID = catalogPtrString(mbid)
	t.LengthMS = catalogPtrInt(duration)
	t.ArtistCredit, err = h.catalogCredit(r, credit)
	if err != nil {
		return t, err
	}
	t.Recording = nil
	if recording.Valid {
		var rec struct {
			ID     string         `json:"id"`
			MBID   *string        `json:"musicbrainz_recording_mbid"`
			Title  string         `json:"title"`
			Length *int64         `json:"length_ms"`
			Credit *catalogCredit `json:"artist_credit"`
		}
		var rmb, rc sql.NullString
		var rl sql.NullInt64
		if err = h.db.QueryRowContext(r.Context(), "SELECT id,musicbrainz_recording_mbid,title,length_ms,artist_credit_id FROM recordings WHERE id=?", recording.String).Scan(&rec.ID, &rmb, &rec.Title, &rl, &rc); err != nil {
			return t, err
		}
		rec.MBID = catalogPtrString(rmb)
		rec.Length = catalogPtrInt(rl)
		rec.Credit, err = h.catalogCredit(r, rc)
		if err != nil {
			return t, err
		}
		t.Recording = rec
	}
	return t, nil
}

func (h *Handler) handleCatalogLibraries(w http.ResponseWriter, r *http.Request) {
	s, ok := h.catalogAuth(w, r)
	if !ok {
		return
	}
	rows, err := h.db.QueryContext(r.Context(), "SELECT DISTINCT l.id,l.name FROM libraries l LEFT JOIN library_access la ON la.library_id=l.id AND la.user_id=? WHERE l.owner_user_id=? OR la.user_id IS NOT NULL ORDER BY l.name COLLATE NOCASE,l.id", s.UserID, s.UserID)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Libraries could not be loaded")
		return
	}
	defer rows.Close()
	items := make([]catalogLibrary, 0)
	for rows.Next() {
		var x catalogLibrary
		if err := rows.Scan(&x.ID, &x.Name); err != nil {
			writeAPIError(w, 500, "internal_error", "Libraries could not be loaded")
			return
		}
		items = append(items, x)
	}
	if err := rows.Err(); err != nil {
		writeAPIError(w, 500, "internal_error", "Libraries could not be loaded")
		return
	}
	writeJSON(w, 200, struct {
		Items []catalogLibrary `json:"items"`
	}{items})
}

func (h *Handler) handleCatalogArtists(w http.ResponseWriter, r *http.Request) {
	s, ok := h.catalogAuth(w, r)
	if !ok {
		return
	}
	limit, offset, ok := catalogPageArgs(w, r)
	if !ok {
		return
	}
	sortBy, order, ok := catalogSort(w, r, []string{"name", "sort_name"}, "sort_name")
	if !ok {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(q) > 200 {
		writeAPIError(w, 400, "invalid_parameter", "Search text is too long")
		return
	}
	where := catalogVisibleArtist("a") + " AND (?='' OR a.name LIKE ? ESCAPE '\\' OR COALESCE(a.sort_name,'') LIKE ? ESCAPE '\\')"
	args := catalogUsers(nil, s.UserID, 4)
	p := catalogLike(q)
	args = append(args, q, p, p)
	total, err := h.catalogCount(r, "SELECT COUNT(*) FROM artists a WHERE "+where, args...)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Artists could not be counted")
		return
	}
	sortExpr := "a.sort_name COLLATE NOCASE"
	if sortBy == "name" {
		sortExpr = "a.name COLLATE NOCASE"
	}
	args = append(args, limit, offset)
	rows, err := h.db.QueryContext(r.Context(), "SELECT a.id,a.musicbrainz_artist_mbid,a.name,a.sort_name,a.disambiguation,a.artist_type FROM artists a WHERE "+where+" ORDER BY "+sortExpr+" "+order+",a.id LIMIT ? OFFSET ?", args...)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Artists could not be loaded")
		return
	}
	defer rows.Close()
	items := make([]catalogArtist, 0)
	for rows.Next() {
		var x catalogArtist
		var mbid, sn, d, typ sql.NullString
		if err := rows.Scan(&x.ID, &mbid, &x.Name, &sn, &d, &typ); err != nil {
			writeAPIError(w, 500, "internal_error", "Artists could not be loaded")
			return
		}
		x.MBID = catalogPtrString(mbid)
		x.SortName = catalogPtrString(sn)
		x.Disambiguation = catalogPtrString(d)
		x.ArtistType = catalogPtrString(typ)
		items = append(items, x)
	}
	if err := rows.Err(); err != nil {
		writeAPIError(w, 500, "internal_error", "Artists could not be loaded")
		return
	}
	writeJSON(w, 200, catalogPage[catalogArtist]{items, catalogPageResult(limit, offset, total)})
}
func (h *Handler) handleCatalogArtist(w http.ResponseWriter, r *http.Request) {
	s, ok := h.catalogAuth(w, r)
	if !ok {
		return
	}
	var x catalogArtist
	var mbid, sn, d, typ sql.NullString
	args := append([]any{r.PathValue("artistId")}, catalogUsers(nil, s.UserID, 4)...)
	err := h.db.QueryRowContext(r.Context(), "SELECT a.id,a.musicbrainz_artist_mbid,a.name,a.sort_name,a.disambiguation,a.artist_type FROM artists a WHERE a.id=? AND "+catalogVisibleArtist("a"), args...).Scan(&x.ID, &mbid, &x.Name, &sn, &d, &typ)
	if err == sql.ErrNoRows {
		writeAPIError(w, 404, "not_found", "Artist was not found")
		return
	}
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Artist could not be loaded")
		return
	}
	x.MBID = catalogPtrString(mbid)
	x.SortName = catalogPtrString(sn)
	x.Disambiguation = catalogPtrString(d)
	x.ArtistType = catalogPtrString(typ)
	writeJSON(w, 200, x)
}

func (h *Handler) handleCatalogAlbumGroups(w http.ResponseWriter, r *http.Request) {
	s, ok := h.catalogAuth(w, r)
	if !ok {
		return
	}
	limit, offset, ok := catalogPageArgs(w, r)
	if !ok {
		return
	}
	sortBy, order, ok := catalogSort(w, r, []string{"title", "artist", "first_release_date"}, "title")
	if !ok {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(q) > 200 {
		writeAPIError(w, 400, "invalid_parameter", "Search text is too long")
		return
	}
	artist := r.URL.Query().Get("artist_id")
	typ := r.URL.Query().Get("primary_type")
	where := "(" + catalogVisibleGroup("rg") + ") AND (?='' OR rg.title LIKE ? ESCAPE '\\') AND (?='' OR rg.primary_type=?) AND (?='' OR EXISTS (SELECT 1 FROM artist_credit_parts p WHERE p.artist_credit_id=rg.artist_credit_id AND p.artist_id=?))"
	args := catalogUsers(nil, s.UserID, 1)
	p := catalogLike(q)
	args = append(args, q, p, typ, typ, artist, artist)
	total, err := h.catalogCount(r, "SELECT COUNT(*) FROM release_groups rg WHERE "+where, args...)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Album groups could not be counted")
		return
	}
	sortExpr := "rg.title COLLATE NOCASE"
	if sortBy == "artist" {
		sortExpr = "(SELECT COALESCE(ac.sort_name,ac.display_name) FROM artist_credits ac WHERE ac.id=rg.artist_credit_id) COLLATE NOCASE"
	}
	if sortBy == "first_release_date" {
		sortExpr = "(SELECT MIN(release_date_text) FROM releases rel WHERE rel.release_group_id=rg.id)"
	}
	args = append(args, limit, offset)
	queryArgs := append(catalogUsers(nil, s.UserID, 2), args...)
	rows, err := h.db.QueryContext(r.Context(), "SELECT rg.id,rg.musicbrainz_releasegroup_mbid,rg.title,rg.artist_credit_id,rg.primary_type,rg.identity_status,rg.disambiguation,(SELECT COUNT(*) FROM releases rel WHERE rel.release_group_id=rg.id),"+catalogAlbumGroupArtworkURLExpression("rg")+" FROM release_groups rg WHERE "+where+" ORDER BY "+sortExpr+" "+order+",rg.id LIMIT ? OFFSET ?", queryArgs...)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Album groups could not be loaded")
		return
	}
	defer rows.Close()
	items := make([]catalogAlbumGroup, 0)
	for rows.Next() {
		var x catalogAlbumGroup
		var mbid, cid, pt, d, artwork sql.NullString
		if err := rows.Scan(&x.ID, &mbid, &x.Title, &cid, &pt, &x.IdentityStatus, &d, &x.ReleaseCount, &artwork); err != nil {
			writeAPIError(w, 500, "internal_error", "Album groups could not be loaded")
			return
		}
		x.MBID = catalogPtrString(mbid)
		x.PrimaryType = catalogPtrString(pt)
		x.Disambiguation = catalogPtrString(d)
		x.ArtworkURL = catalogPtrString(artwork)
		x.SecondaryTypes = make([]string, 0)
		x.ArtistCredit, err = h.catalogCredit(r, cid)
		if err != nil {
			writeAPIError(w, 500, "internal_error", "Artist credit could not be loaded")
			return
		}
		items = append(items, x)
	}
	if err := rows.Err(); err != nil {
		writeAPIError(w, 500, "internal_error", "Album groups could not be loaded")
		return
	}
	for i := range items {
		rr, e := h.db.QueryContext(r.Context(), "SELECT secondary_type FROM release_group_secondary_types WHERE release_group_id=? ORDER BY position", items[i].ID)
		if e != nil {
			writeAPIError(w, 500, "internal_error", "Album types could not be loaded")
			return
		}
		for rr.Next() {
			var v string
			if e = rr.Scan(&v); e != nil {
				rr.Close()
				writeAPIError(w, 500, "internal_error", "Album types could not be loaded")
				return
			}
			items[i].SecondaryTypes = append(items[i].SecondaryTypes, v)
		}
		e = rr.Err()
		rr.Close()
		if e != nil {
			writeAPIError(w, 500, "internal_error", "Album types could not be loaded")
			return
		}
	}
	writeJSON(w, 200, catalogPage[catalogAlbumGroup]{items, catalogPageResult(limit, offset, total)})
}
func (h *Handler) handleCatalogAlbumGroup(w http.ResponseWriter, r *http.Request) {
	s, ok := h.catalogAuth(w, r)
	if !ok {
		return
	}
	id := r.PathValue("albumGroupId")
	var x catalogAlbumGroup
	var mbid, cid, pt, d, artwork sql.NullString
	queryArgs := append(catalogUsers(nil, s.UserID, 2), id, s.UserID, s.UserID)
	err := h.db.QueryRowContext(r.Context(), "SELECT rg.id,rg.musicbrainz_releasegroup_mbid,rg.title,rg.artist_credit_id,rg.primary_type,rg.identity_status,rg.disambiguation,(SELECT COUNT(*) FROM releases rel WHERE rel.release_group_id=rg.id),"+catalogAlbumGroupArtworkURLExpression("rg")+" FROM release_groups rg WHERE rg.id=? AND "+catalogVisibleGroup("rg"), queryArgs...).Scan(&x.ID, &mbid, &x.Title, &cid, &pt, &x.IdentityStatus, &d, &x.ReleaseCount, &artwork)
	if err == sql.ErrNoRows {
		writeAPIError(w, 404, "not_found", "Album group was not found")
		return
	}
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Album group could not be loaded")
		return
	}
	x.MBID = catalogPtrString(mbid)
	x.PrimaryType = catalogPtrString(pt)
	x.Disambiguation = catalogPtrString(d)
	x.ArtworkURL = catalogPtrString(artwork)
	x.SecondaryTypes = make([]string, 0)
	x.ArtistCredit, err = h.catalogCredit(r, cid)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Artist credit could not be loaded")
		return
	}
	rows, err := h.db.QueryContext(r.Context(), "SELECT secondary_type FROM release_group_secondary_types WHERE release_group_id=? ORDER BY position", id)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Album types could not be loaded")
		return
	}
	defer rows.Close()
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			writeAPIError(w, 500, "internal_error", "Album types could not be loaded")
			return
		}
		x.SecondaryTypes = append(x.SecondaryTypes, v)
	}
	if err := rows.Err(); err != nil {
		writeAPIError(w, 500, "internal_error", "Album types could not be loaded")
		return
	}
	writeJSON(w, 200, x)
}

func (h *Handler) handleCatalogReleases(w http.ResponseWriter, r *http.Request) {
	s, ok := h.catalogAuth(w, r)
	if !ok {
		return
	}
	limit, offset, ok := catalogPageArgs(w, r)
	if !ok {
		return
	}
	sortBy, order, ok := catalogSort(w, r, []string{"title", "date"}, "date")
	if !ok {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(q) > 200 {
		writeAPIError(w, 400, "invalid_parameter", "Search text is too long")
		return
	}
	group := r.URL.Query().Get("album_group_id")
	artist := r.URL.Query().Get("artist_id")
	where := "(" + catalogVisibleRelease("rel") + ") AND (?='' OR rel.title LIKE ? ESCAPE '\\') AND (?='' OR rel.release_group_id=?) AND (?='' OR EXISTS (SELECT 1 FROM artist_credit_parts p WHERE p.artist_credit_id=rel.artist_credit_id AND p.artist_id=?))"
	args := catalogUsers(nil, s.UserID, 1)
	p := catalogLike(q)
	args = append(args, q, p, group, group, artist, artist)
	total, err := h.catalogCount(r, "SELECT COUNT(*) FROM releases rel WHERE "+where, args...)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Releases could not be counted")
		return
	}
	sortExpr := "rel.title COLLATE NOCASE"
	if sortBy == "date" {
		sortExpr = "COALESCE(rel.release_date_text,'')"
	}
	args = append(args, limit, offset)
	queryArgs := append(catalogUsers(nil, s.UserID, 1), args...)
	rows, err := h.db.QueryContext(r.Context(), "SELECT rel.id,rel.release_group_id,rel.musicbrainz_release_mbid,rel.title,rel.artist_credit_id,rel.release_date_text,rel.country_code,rel.status,rel.barcode,rel.packaging,rel.disambiguation,rel.identity_status,"+catalogReleaseArtworkURLExpression("rel")+" FROM releases rel WHERE "+where+" ORDER BY "+sortExpr+" "+order+",rel.id LIMIT ? OFFSET ?", queryArgs...)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Releases could not be loaded")
		return
	}
	defer rows.Close()
	items := make([]catalogRelease, 0)
	for rows.Next() {
		x, e := scanCatalogRelease(rows)
		if e != nil {
			writeAPIError(w, 500, "internal_error", "Releases could not be loaded")
			return
		}
		items = append(items, x)
	}
	if err := rows.Err(); err != nil {
		writeAPIError(w, 500, "internal_error", "Releases could not be loaded")
		return
	}
	for i := range items {
		var cid sql.NullString
		if err := h.db.QueryRowContext(r.Context(), "SELECT artist_credit_id FROM releases WHERE id=?", items[i].ID).Scan(&cid); err != nil {
			writeAPIError(w, 500, "internal_error", "Release credits could not be loaded")
			return
		}
		items[i].ArtistCredit, err = h.catalogCredit(r, cid)
		if err != nil {
			writeAPIError(w, 500, "internal_error", "Release credits could not be loaded")
			return
		}
	}
	writeJSON(w, 200, catalogPage[catalogRelease]{items, catalogPageResult(limit, offset, total)})
}
func scanCatalogRelease(rows *sql.Rows) (catalogRelease, error) {
	var x catalogRelease
	var mbid, cid, date, country, status, barcode, packaging, d, artwork sql.NullString
	err := rows.Scan(&x.ID, &x.AlbumGroupID, &mbid, &x.Title, &cid, &date, &country, &status, &barcode, &packaging, &d, &x.IdentityStatus, &artwork)
	x.MBID = catalogPtrString(mbid)
	x.ReleaseDate = catalogPtrString(date)
	x.CountryCode = catalogPtrString(country)
	x.Status = catalogPtrString(status)
	x.Barcode = catalogPtrString(barcode)
	x.Packaging = catalogPtrString(packaging)
	x.Disambiguation = catalogPtrString(d)
	x.ArtworkURL = catalogPtrString(artwork)
	return x, err
}
func (h *Handler) handleCatalogRelease(w http.ResponseWriter, r *http.Request) {
	s, ok := h.catalogAuth(w, r)
	if !ok {
		return
	}
	var x catalogRelease
	var mbid, cid, date, country, status, barcode, packaging, d, artwork sql.NullString
	queryArgs := append(catalogUsers(nil, s.UserID, 1), r.PathValue("releaseId"), s.UserID, s.UserID)
	err := h.db.QueryRowContext(r.Context(), "SELECT rel.id,rel.release_group_id,rel.musicbrainz_release_mbid,rel.title,rel.artist_credit_id,rel.release_date_text,rel.country_code,rel.status,rel.barcode,rel.packaging,rel.disambiguation,rel.identity_status,"+catalogReleaseArtworkURLExpression("rel")+" FROM releases rel WHERE rel.id=? AND "+catalogVisibleRelease("rel"), queryArgs...).Scan(&x.ID, &x.AlbumGroupID, &mbid, &x.Title, &cid, &date, &country, &status, &barcode, &packaging, &d, &x.IdentityStatus, &artwork)
	if err == sql.ErrNoRows {
		writeAPIError(w, 404, "not_found", "Release was not found")
		return
	}
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Release could not be loaded")
		return
	}
	x.MBID = catalogPtrString(mbid)
	x.ReleaseDate = catalogPtrString(date)
	x.CountryCode = catalogPtrString(country)
	x.Status = catalogPtrString(status)
	x.Barcode = catalogPtrString(barcode)
	x.Packaging = catalogPtrString(packaging)
	x.Disambiguation = catalogPtrString(d)
	x.ArtworkURL = catalogPtrString(artwork)
	x.ArtistCredit, err = h.catalogCredit(r, cid)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Release credit could not be loaded")
		return
	}
	type label struct {
		Name     string  `json:"name"`
		MBID     *string `json:"label_mbid"`
		Catalog  *string `json:"catalog_number"`
		Position int     `json:"position"`
	}
	type medium struct {
		ID       string         `json:"id"`
		Position int            `json:"position"`
		Format   *string        `json:"format"`
		Title    *string        `json:"title"`
		DiscIDs  []string       `json:"disc_ids"`
		Tracks   []catalogTrack `json:"tracks"`
	}
	result := struct {
		catalogRelease
		Media  []medium `json:"media"`
		Labels []label  `json:"labels"`
	}{catalogRelease: x, Media: make([]medium, 0), Labels: make([]label, 0)}
	rows, err := h.db.QueryContext(r.Context(), "SELECT label_name,label_mbid,catalog_number,position FROM release_labels WHERE release_id=? ORDER BY position,id", x.ID)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Release labels could not be loaded")
		return
	}
	for rows.Next() {
		var l label
		var mb, cn sql.NullString
		if err := rows.Scan(&l.Name, &mb, &cn, &l.Position); err != nil {
			rows.Close()
			writeAPIError(w, 500, "internal_error", "Release labels could not be loaded")
			return
		}
		l.MBID = catalogPtrString(mb)
		l.Catalog = catalogPtrString(cn)
		result.Labels = append(result.Labels, l)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Release labels could not be loaded")
		return
	}
	mediaRows, err := h.db.QueryContext(r.Context(), "SELECT id,position,format,title FROM release_media WHERE release_id=? ORDER BY position", x.ID)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Release media could not be loaded")
		return
	}
	for mediaRows.Next() {
		var m medium
		var f, t sql.NullString
		if err := mediaRows.Scan(&m.ID, &m.Position, &f, &t); err != nil {
			mediaRows.Close()
			writeAPIError(w, 500, "internal_error", "Release media could not be loaded")
			return
		}
		m.Format = catalogPtrString(f)
		m.Title = catalogPtrString(t)
		m.DiscIDs = make([]string, 0)
		m.Tracks = make([]catalogTrack, 0)
		discRows, e := h.db.QueryContext(r.Context(), "SELECT disc_id FROM medium_disc_ids WHERE medium_id=? ORDER BY id", m.ID)
		if e != nil {
			mediaRows.Close()
			writeAPIError(w, 500, "internal_error", "Disc IDs could not be loaded")
			return
		}
		for discRows.Next() {
			var v string
			if e = discRows.Scan(&v); e != nil {
				discRows.Close()
				mediaRows.Close()
				writeAPIError(w, 500, "internal_error", "Disc IDs could not be loaded")
				return
			}
			m.DiscIDs = append(m.DiscIDs, v)
		}
		e = discRows.Err()
		discRows.Close()
		if e != nil {
			mediaRows.Close()
			writeAPIError(w, 500, "internal_error", "Disc IDs could not be loaded")
			return
		}
		tr, e := h.db.QueryContext(r.Context(), "SELECT id FROM release_tracks WHERE medium_id=? ORDER BY position", m.ID)
		if e != nil {
			mediaRows.Close()
			writeAPIError(w, 500, "internal_error", "Release tracks could not be loaded")
			return
		}
		ids := make([]string, 0)
		for tr.Next() {
			var tid string
			if e = tr.Scan(&tid); e != nil {
				tr.Close()
				mediaRows.Close()
				writeAPIError(w, 500, "internal_error", "Release tracks could not be loaded")
				return
			}
			ids = append(ids, tid)
		}
		e = tr.Err()
		tr.Close()
		if e != nil {
			mediaRows.Close()
			writeAPIError(w, 500, "internal_error", "Release tracks could not be loaded")
			return
		}
		for _, tid := range ids {
			item, e := h.catalogTrack(r, tid, s.UserID)
			if e != nil {
				mediaRows.Close()
				writeAPIError(w, 500, "internal_error", "Release track could not be loaded")
				return
			}
			m.Tracks = append(m.Tracks, item)
		}
		result.Media = append(result.Media, m)
	}
	err = mediaRows.Err()
	mediaRows.Close()
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Release media could not be loaded")
		return
	}
	writeJSON(w, 200, result)
}

func (h *Handler) handleCatalogTracks(w http.ResponseWriter, r *http.Request) {
	s, ok := h.catalogAuth(w, r)
	if !ok {
		return
	}
	limit, offset, ok := catalogPageArgs(w, r)
	if !ok {
		return
	}
	sortBy, order, ok := catalogSort(w, r, []string{"title", "artist", "album", "position"}, "title")
	if !ok {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(q) > 200 {
		writeAPIError(w, 400, "invalid_parameter", "Search text is too long")
		return
	}
	artist := r.URL.Query().Get("artist_id")
	group := r.URL.Query().Get("album_group_id")
	release := r.URL.Query().Get("release_id")
	genre := r.URL.Query().Get("genre_id")
	where := "(" + catalogVisibleTrack("rt") + ") AND (?='' OR rt.title LIKE ? ESCAPE '\\') AND (?='' OR EXISTS (SELECT 1 FROM artist_credit_parts p WHERE p.artist_credit_id=rt.artist_credit_id AND p.artist_id=?)) AND (?='' OR EXISTS (SELECT 1 FROM release_media rm2 JOIN releases rel2 ON rel2.id=rm2.release_id WHERE rm2.id=rt.medium_id AND rel2.release_group_id=?)) AND (?='' OR rm.release_id=?) AND (?='' OR EXISTS (SELECT 1 FROM audio_file_genres ag JOIN audio_files af ON af.id=ag.audio_file_id WHERE af.release_track_id=rt.id AND af.scan_status='indexed' AND ag.genre_id=? AND " + catalogVisibleFile("af") + "))"
	args := catalogUsers(nil, s.UserID, 1)
	p := catalogLike(q)
	args = append(args, q, p, artist, artist, group, group, release, release, genre, genre)
	args = catalogUsers(args, s.UserID, 1)
	total, err := h.catalogCount(r, "SELECT COUNT(*) FROM release_tracks rt JOIN release_media rm ON rm.id=rt.medium_id WHERE "+where, args...)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Tracks could not be counted")
		return
	}
	sortExpr := "rt.title COLLATE NOCASE"
	switch sortBy {
	case "artist":
		sortExpr = "(SELECT COALESCE(ac.sort_name,ac.display_name) FROM artist_credits ac WHERE ac.id=rt.artist_credit_id) COLLATE NOCASE"
	case "album":
		sortExpr = "(SELECT rg.title FROM release_groups rg JOIN releases rel ON rel.release_group_id=rg.id JOIN release_media rm2 ON rm2.release_id=rel.id WHERE rm2.id=rt.medium_id) COLLATE NOCASE"
	case "position":
		sortExpr = "rm.release_id,rm.position,rt.position"
	}
	args = append(args, limit, offset)
	rows, err := h.db.QueryContext(r.Context(), "SELECT rt.id FROM release_tracks rt JOIN release_media rm ON rm.id=rt.medium_id WHERE "+where+" ORDER BY "+sortExpr+" "+order+",rt.id LIMIT ? OFFSET ?", args...)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Tracks could not be loaded")
		return
	}
	defer rows.Close()
	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			writeAPIError(w, 500, "internal_error", "Tracks could not be loaded")
			return
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		writeAPIError(w, 500, "internal_error", "Tracks could not be loaded")
		return
	}
	items := make([]catalogTrack, 0, len(ids))
	for _, id := range ids {
		x, err := h.catalogTrack(r, id, s.UserID)
		if err != nil {
			writeAPIError(w, 500, "internal_error", "Track details could not be loaded")
			return
		}
		items = append(items, x)
	}
	writeJSON(w, 200, catalogPage[catalogTrack]{items, catalogPageResult(limit, offset, total)})
}
func (h *Handler) handleCatalogTrack(w http.ResponseWriter, r *http.Request) {
	s, ok := h.catalogAuth(w, r)
	if !ok {
		return
	}
	x, err := h.catalogTrack(r, r.PathValue("trackId"), s.UserID)
	if err == sql.ErrNoRows {
		writeAPIError(w, 404, "not_found", "Track was not found")
		return
	}
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Track could not be loaded")
		return
	}
	writeJSON(w, 200, x)
}
func (h *Handler) handleCatalogTrackFiles(w http.ResponseWriter, r *http.Request) {
	s, ok := h.catalogAuth(w, r)
	if !ok {
		return
	}
	id := r.PathValue("trackId")
	var exists int
	err := h.db.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM release_tracks rt WHERE rt.id=? AND "+catalogVisibleTrack("rt")+")", id, s.UserID, s.UserID).Scan(&exists)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Track could not be checked")
		return
	}
	if exists == 0 {
		writeAPIError(w, 404, "not_found", "Track was not found")
		return
	}
	rows, err := h.db.QueryContext(r.Context(), "SELECT af.id FROM audio_files af WHERE af.release_track_id=? AND af.scan_status='indexed' AND "+catalogVisibleFile("af")+" ORDER BY af.file_size_bytes DESC,af.id", id, s.UserID, s.UserID)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Track files could not be loaded")
		return
	}
	defer rows.Close()
	ids := make([]string, 0)
	for rows.Next() {
		var fid string
		if err := rows.Scan(&fid); err != nil {
			writeAPIError(w, 500, "internal_error", "Track files could not be loaded")
			return
		}
		ids = append(ids, fid)
	}
	if err := rows.Err(); err != nil {
		writeAPIError(w, 500, "internal_error", "Track files could not be loaded")
		return
	}
	items := make([]catalogFile, 0, len(ids))
	for _, fid := range ids {
		x, err := h.catalogFile(r, fid, s.UserID)
		if err != nil {
			writeAPIError(w, 500, "internal_error", "Audio files could not be loaded")
			return
		}
		items = append(items, x)
	}
	writeJSON(w, 200, struct {
		Items []catalogFile `json:"items"`
	}{items})
}

func (h *Handler) handleCatalogFiles(w http.ResponseWriter, r *http.Request) {
	s, ok := h.catalogAuth(w, r)
	if !ok {
		return
	}
	limit, offset, ok := catalogPageArgs(w, r)
	if !ok {
		return
	}
	sortBy, order, ok := catalogSort(w, r, []string{"file_name", "title", "artist", "album", "duration"}, "title")
	if !ok {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(q) > 200 {
		writeAPIError(w, 400, "invalid_parameter", "Search text is too long")
		return
	}
	codec := r.URL.Query().Get("codec")
	container := r.URL.Query().Get("container")
	genre := r.URL.Query().Get("genre_id")
	artist := r.URL.Query().Get("artist_id")
	group := r.URL.Query().Get("album_group_id")
	where := "af.scan_status='indexed' AND " + catalogVisibleFile("af") + " AND (?='' OR af.file_name LIKE ? ESCAPE '\\' OR EXISTS (SELECT 1 FROM recordings rec WHERE rec.id=af.recording_id AND rec.title LIKE ? ESCAPE '\\') OR EXISTS (SELECT 1 FROM release_tracks rt WHERE rt.id=af.release_track_id AND rt.title LIKE ? ESCAPE '\\')) AND (?='' OR af.audio_codec=?) AND (?='' OR af.container_format=?) AND (?='' OR EXISTS (SELECT 1 FROM audio_file_genres ag WHERE ag.audio_file_id=af.id AND ag.genre_id=?)) AND (?='' OR EXISTS (SELECT 1 FROM release_tracks rt WHERE rt.id=af.release_track_id AND EXISTS (SELECT 1 FROM artist_credit_parts p WHERE p.artist_credit_id=rt.artist_credit_id AND p.artist_id=?))) AND (?='' OR EXISTS (SELECT 1 FROM release_tracks rt JOIN release_media rm ON rm.id=rt.medium_id JOIN releases rel ON rel.id=rm.release_id WHERE rt.id=af.release_track_id AND rel.release_group_id=?))"
	args := catalogUsers(nil, s.UserID, 1)
	p := catalogLike(q)
	args = append(args, q, p, p, p, codec, codec, container, container, genre, genre, artist, artist, group, group)
	total, err := h.catalogCount(r, "SELECT COUNT(*) FROM audio_files af WHERE "+where, args...)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Audio files could not be counted")
		return
	}
	sortExpr := "COALESCE((SELECT rec.title FROM recordings rec WHERE rec.id=af.recording_id),(SELECT rt.title FROM release_tracks rt WHERE rt.id=af.release_track_id),af.file_name) COLLATE NOCASE"
	switch sortBy {
	case "file_name":
		sortExpr = "af.file_name COLLATE NOCASE"
	case "artist":
		sortExpr = "COALESCE((SELECT ac.display_name FROM artist_credits ac JOIN recordings rec ON rec.artist_credit_id=ac.id WHERE rec.id=af.recording_id),(SELECT ac.display_name FROM artist_credits ac JOIN release_tracks rt ON rt.artist_credit_id=ac.id WHERE rt.id=af.release_track_id),'') COLLATE NOCASE"
	case "album":
		sortExpr = "COALESCE((SELECT rg.title FROM release_groups rg JOIN releases rel ON rel.release_group_id=rg.id JOIN release_media rm ON rm.release_id=rel.id JOIN release_tracks rt ON rt.medium_id=rm.id WHERE rt.id=af.release_track_id),'') COLLATE NOCASE"
	case "duration":
		sortExpr = "COALESCE(af.duration_ms,0)"
	}
	args = append(args, limit, offset)
	rows, err := h.db.QueryContext(r.Context(), "SELECT af.id FROM audio_files af WHERE "+where+" ORDER BY "+sortExpr+" "+order+",af.id LIMIT ? OFFSET ?", args...)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Audio files could not be loaded")
		return
	}
	defer rows.Close()
	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			writeAPIError(w, 500, "internal_error", "Audio files could not be loaded")
			return
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		writeAPIError(w, 500, "internal_error", "Audio files could not be loaded")
		return
	}
	items := make([]catalogFile, 0, len(ids))
	for _, id := range ids {
		x, err := h.catalogFile(r, id, s.UserID)
		if err != nil {
			writeAPIError(w, 500, "internal_error", "Audio files could not be loaded")
			return
		}
		items = append(items, x)
	}
	writeJSON(w, 200, catalogPage[catalogFile]{items, catalogPageResult(limit, offset, total)})
}
func (h *Handler) handleCatalogFile(w http.ResponseWriter, r *http.Request) {
	s, ok := h.catalogAuth(w, r)
	if !ok {
		return
	}
	x, err := h.catalogFile(r, r.PathValue("fileId"), s.UserID)
	if err == sql.ErrNoRows {
		writeAPIError(w, 404, "not_found", "Audio file was not found")
		return
	}
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Audio file could not be loaded")
		return
	}
	writeJSON(w, 200, x)
}
func (h *Handler) handleCatalogFileTags(w http.ResponseWriter, r *http.Request) {
	s, ok := h.catalogAuth(w, r)
	if !ok {
		return
	}
	limit, offset, ok := catalogPageArgs(w, r)
	if !ok {
		return
	}
	id := r.PathValue("fileId")
	var exists int
	err := h.db.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM audio_files af WHERE af.id=? AND af.scan_status='indexed' AND "+catalogVisibleFile("af")+")", id, s.UserID, s.UserID).Scan(&exists)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "File could not be checked")
		return
	}
	if exists == 0 {
		writeAPIError(w, 404, "not_found", "Audio file was not found")
		return
	}
	total, err := h.catalogCount(r, "SELECT COUNT(*) FROM file_tags WHERE audio_file_id=?", id)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "File tags could not be counted")
		return
	}
	rows, err := h.db.QueryContext(r.Context(), "SELECT source_format,source_tag_name,canonical_name,value_text,value_index,description,language FROM file_tags WHERE audio_file_id=? ORDER BY COALESCE(canonical_name,source_tag_name),value_index,id LIMIT ? OFFSET ?", id, limit, offset)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "File tags could not be loaded")
		return
	}
	defer rows.Close()
	items := make([]catalogFileTag, 0)
	for rows.Next() {
		var x catalogFileTag
		var c, d, l sql.NullString
		if err := rows.Scan(&x.SourceFormat, &x.SourceTagName, &c, &x.ValueText, &x.ValueIndex, &d, &l); err != nil {
			writeAPIError(w, 500, "internal_error", "File tags could not be loaded")
			return
		}
		x.CanonicalName = catalogPtrString(c)
		x.Description = catalogPtrString(d)
		x.Language = catalogPtrString(l)
		items = append(items, x)
	}
	if err := rows.Err(); err != nil {
		writeAPIError(w, 500, "internal_error", "File tags could not be loaded")
		return
	}
	writeJSON(w, 200, catalogPage[catalogFileTag]{items, catalogPageResult(limit, offset, total)})
}

func (h *Handler) handleCatalogGenres(w http.ResponseWriter, r *http.Request) {
	s, ok := h.catalogAuth(w, r)
	if !ok {
		return
	}
	limit, offset, ok := catalogPageArgs(w, r)
	if !ok {
		return
	}
	_, order, ok := catalogSort(w, r, []string{"name"}, "name")
	if !ok {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(q) > 200 {
		writeAPIError(w, 400, "invalid_parameter", "Search text is too long")
		return
	}
	where := "EXISTS (SELECT 1 FROM audio_file_genres ag JOIN audio_files af ON af.id=ag.audio_file_id WHERE ag.genre_id=g.id AND af.scan_status='indexed' AND " + catalogVisibleFile("af") + ") AND (?='' OR g.name LIKE ? ESCAPE '\\')"
	args := catalogUsers(nil, s.UserID, 1)
	args = append(args, q, catalogLike(q))
	total, err := h.catalogCount(r, "SELECT COUNT(*) FROM genres g WHERE "+where, args...)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Genres could not be counted")
		return
	}
	args = append(args, limit, offset)
	rows, err := h.db.QueryContext(r.Context(), "SELECT g.id,g.name FROM genres g WHERE "+where+" ORDER BY g.name COLLATE NOCASE "+order+",g.id LIMIT ? OFFSET ?", args...)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Genres could not be loaded")
		return
	}
	defer rows.Close()
	items := make([]catalogGenre, 0)
	for rows.Next() {
		var x catalogGenre
		if err := rows.Scan(&x.ID, &x.Name); err != nil {
			writeAPIError(w, 500, "internal_error", "Genres could not be loaded")
			return
		}
		items = append(items, x)
	}
	if err := rows.Err(); err != nil {
		writeAPIError(w, 500, "internal_error", "Genres could not be loaded")
		return
	}
	writeJSON(w, 200, catalogPage[catalogGenre]{items, catalogPageResult(limit, offset, total)})
}

func (h *Handler) handleCatalogSearch(w http.ResponseWriter, r *http.Request) {
	s, ok := h.catalogAuth(w, r)
	if !ok {
		return
	}
	limit, offset, ok := catalogPageArgs(w, r)
	if !ok {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" || utf8.RuneCountInString(q) > 200 {
		writeAPIError(w, 400, "invalid_parameter", "q must contain 1 to 200 characters")
		return
	}
	allowed := map[string]bool{"artist": true, "album_group": true, "release": true, "track": true, "file": true, "genre": true}
	types := map[string]bool{}
	raw := r.URL.Query().Get("types")
	if raw == "" {
		for k := range allowed {
			types[k] = true
		}
	} else {
		for _, v := range strings.Split(raw, ",") {
			v = strings.TrimSpace(v)
			if !allowed[v] {
				writeAPIError(w, 400, "invalid_parameter", "Unsupported search resource type")
				return
			}
			types[v] = true
		}
	}
	p := catalogLike(q)
	parts := make([]string, 0)
	args := make([]any, 0)
	add := func(sqlText string, userSlots int, values ...any) {
		parts = append(parts, sqlText)
		args = catalogUsers(args, s.UserID, userSlots)
		args = append(args, values...)
	}
	if types["artist"] {
		add("SELECT 'artist' AS resource_type,a.id AS id,a.name AS title,NULL AS subtitle,NULL AS artwork_url FROM artists a WHERE "+catalogVisibleArtist("a")+" AND a.name LIKE ? ESCAPE '\\'", 4, p)
	}
	if types["album_group"] {
		args = catalogUsers(args, s.UserID, 2)
		add("SELECT 'album_group' AS resource_type,rg.id AS id,rg.title AS title,(SELECT ac.display_name FROM artist_credits ac WHERE ac.id=rg.artist_credit_id) AS subtitle,"+catalogAlbumGroupArtworkURLExpression("rg")+" AS artwork_url FROM release_groups rg WHERE "+catalogVisibleGroup("rg")+" AND rg.title LIKE ? ESCAPE '\\'", 1, p)
	}
	if types["release"] {
		args = catalogUsers(args, s.UserID, 1)
		add("SELECT 'release' AS resource_type,rel.id AS id,rel.title AS title,(SELECT ac.display_name FROM artist_credits ac WHERE ac.id=rel.artist_credit_id) AS subtitle,"+catalogReleaseArtworkURLExpression("rel")+" AS artwork_url FROM releases rel WHERE "+catalogVisibleRelease("rel")+" AND rel.title LIKE ? ESCAPE '\\'", 1, p)
	}
	if types["track"] {
		add("SELECT 'track' AS resource_type,rt.id AS id,rt.title AS title,(SELECT rel.title FROM release_media rm JOIN releases rel ON rel.id=rm.release_id WHERE rm.id=rt.medium_id) AS subtitle,NULL AS artwork_url FROM release_tracks rt WHERE "+catalogVisibleTrack("rt")+" AND rt.title LIKE ? ESCAPE '\\'", 1, p)
	}
	if types["file"] {
		add("SELECT 'file' AS resource_type,af.id AS id,af.file_name AS title,(SELECT rec.title FROM recordings rec WHERE rec.id=af.recording_id) AS subtitle,NULL AS artwork_url FROM audio_files af WHERE af.scan_status='indexed' AND "+catalogVisibleFile("af")+" AND af.file_name LIKE ? ESCAPE '\\'", 1, p)
	}
	if types["genre"] {
		add("SELECT 'genre' AS resource_type,g.id AS id,g.name AS title,NULL AS subtitle,NULL AS artwork_url FROM genres g WHERE EXISTS (SELECT 1 FROM audio_file_genres ag JOIN audio_files af ON af.id=ag.audio_file_id WHERE ag.genre_id=g.id AND af.scan_status='indexed' AND "+catalogVisibleFile("af")+") AND g.name LIKE ? ESCAPE '\\'", 1, p)
	}
	if len(parts) == 0 {
		writeJSON(w, 200, catalogPage[catalogSearchResult]{[]catalogSearchResult{}, catalogPageResult(limit, offset, 0)})
		return
	}
	total, err := h.catalogCount(r, "SELECT COUNT(*) FROM ("+strings.Join(parts, " UNION ALL ")+")", args...)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Search could not be completed")
		return
	}
	args = append(args, limit, offset)
	rows, err := h.db.QueryContext(r.Context(), "SELECT resource_type,id,title,subtitle,artwork_url FROM ("+strings.Join(parts, " UNION ALL ")+") ORDER BY title COLLATE NOCASE,resource_type,id LIMIT ? OFFSET ?", args...)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Search could not be completed")
		return
	}
	defer rows.Close()
	items := make([]catalogSearchResult, 0)
	for rows.Next() {
		var x catalogSearchResult
		var sub, art sql.NullString
		if err := rows.Scan(&x.ResourceType, &x.ID, &x.Title, &sub, &art); err != nil {
			writeAPIError(w, 500, "internal_error", "Search results could not be loaded")
			return
		}
		x.Subtitle = catalogPtrString(sub)
		x.ArtworkURL = catalogPtrString(art)
		items = append(items, x)
	}
	if err := rows.Err(); err != nil {
		writeAPIError(w, 500, "internal_error", "Search results could not be loaded")
		return
	}
	writeJSON(w, 200, catalogPage[catalogSearchResult]{items, catalogPageResult(limit, offset, total)})
}

func (h *Handler) handleCatalogRandomTracks(w http.ResponseWriter, r *http.Request) {
	s, ok := h.catalogAuth(w, r)
	if !ok {
		return
	}
	limit := 25
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil || n < 1 || n > 100 {
			writeAPIError(w, 400, "invalid_parameter", "Random track limit must be between 1 and 100")
			return
		}
		limit = n
	}
	artist := r.URL.Query().Get("artist_id")
	group := r.URL.Query().Get("album_group_id")
	genre := r.URL.Query().Get("genre_id")
	codec := r.URL.Query().Get("codec")
	where := "af.scan_status='indexed' AND " + catalogVisibleFile("af") + " AND (?='' OR EXISTS (SELECT 1 FROM artist_credit_parts p WHERE p.artist_credit_id=rt.artist_credit_id AND p.artist_id=?)) AND (?='' OR rel.release_group_id=?) AND (?='' OR EXISTS (SELECT 1 FROM audio_file_genres ag WHERE ag.audio_file_id=af.id AND ag.genre_id=?)) AND (?='' OR af.audio_codec=?)"
	args := catalogUsers(nil, s.UserID, 1)
	args = append(args, artist, artist, group, group, genre, genre, codec, codec, limit)
	rows, err := h.db.QueryContext(r.Context(), "SELECT rt.id,af.id FROM audio_files af JOIN release_tracks rt ON rt.id=af.release_track_id JOIN release_media rm ON rm.id=rt.medium_id JOIN releases rel ON rel.id=rm.release_id WHERE "+where+" ORDER BY RANDOM() LIMIT ?", args...)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Random tracks could not be selected")
		return
	}
	defer rows.Close()
	type pair struct{ track, file string }
	pairs := make([]pair, 0, limit)
	for rows.Next() {
		var x pair
		if err := rows.Scan(&x.track, &x.file); err != nil {
			writeAPIError(w, 500, "internal_error", "Random tracks could not be selected")
			return
		}
		pairs = append(pairs, x)
	}
	if err := rows.Err(); err != nil {
		writeAPIError(w, 500, "internal_error", "Random tracks could not be selected")
		return
	}
	items := make([]catalogRandomItem, 0, len(pairs))
	for _, p := range pairs {
		t, e := h.catalogTrack(r, p.track, s.UserID)
		if e != nil {
			writeAPIError(w, 500, "internal_error", "Random track details could not be loaded")
			return
		}
		f, e := h.catalogFile(r, p.file, s.UserID)
		if e != nil {
			writeAPIError(w, 500, "internal_error", "Random file details could not be loaded")
			return
		}
		items = append(items, catalogRandomItem{t, f})
	}
	writeJSON(w, 200, struct {
		Items []catalogRandomItem `json:"items"`
	}{items})
}
