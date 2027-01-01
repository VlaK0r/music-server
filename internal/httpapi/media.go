package httpapi

import (
	"database/sql"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type mediaAsset struct {
	ID           string
	SHA256       string
	MIMEType     string
	RelativePath string
}

func (h *Handler) mediaSession(w http.ResponseWriter, r *http.Request, allowHead bool) (authenticatedSession, bool) {
	if r.Method != http.MethodGet && !(allowHead && r.Method == http.MethodHead) {
		if allowHead {
			w.Header().Set("Allow", "GET, HEAD")
			writeJSON(w, http.StatusMethodNotAllowed, statusResponse{Status: "method_not_allowed"})
		} else {
			methodNotAllowed(w, http.MethodGet)
		}
		return authenticatedSession{}, false
	}
	return h.authenticateRequest(w, r)
}

func (h *Handler) handleMediaStream(w http.ResponseWriter, r *http.Request) {
	session, ok := h.mediaSession(w, r, true)
	if !ok {
		return
	}
	fileID := r.PathValue("fileId")

	var rootPath, relativePath, fileName string
	var modifiedAtNS sql.NullInt64
	var contentHash, containerFormat, audioCodec sql.NullString
	err := h.db.QueryRowContext(r.Context(),
		"SELECT lr.configured_path,af.relative_path,af.file_name,"+
			"af.modified_at_ns,af.content_hash_sha256,af.container_format,af.audio_codec "+
			"FROM audio_files af JOIN library_roots lr ON lr.id=af.library_root_id "+
			"JOIN libraries l ON l.id=lr.library_id "+
			"WHERE af.id=? AND af.scan_status='indexed' AND "+
			"(l.owner_user_id=? OR EXISTS (SELECT 1 FROM library_access la "+
			"WHERE la.library_id=l.id AND la.user_id=?))",
		fileID, session.UserID, session.UserID,
	).Scan(&rootPath, &relativePath, &fileName, &modifiedAtNS, &contentHash, &containerFormat, &audioCodec)
	if err == sql.ErrNoRows {
		writeAPIError(w, http.StatusNotFound, "not_found", "Audio file was not found.")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "Audio stream metadata could not be loaded.")
		return
	}

	source, err := openConfinedFile(rootPath, relativePath)
	if err != nil {
		if os.IsNotExist(err) || errorsIsPathUnsafe(err) {
			writeAPIError(w, http.StatusNotFound, "not_found", "Audio file is no longer available.")
			return
		}
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "Audio file could not be opened.")
		return
	}
	defer source.Close()

	info, err := source.Stat()
	if err != nil || !info.Mode().IsRegular() {
		writeAPIError(w, http.StatusNotFound, "not_found", "Audio file is no longer available.")
		return
	}
	modTime := info.ModTime()
	if modifiedAtNS.Valid && modifiedAtNS.Int64 > 0 && modifiedAtNS.Int64 == info.ModTime().UnixNano() {
		modTime = time.Unix(0, modifiedAtNS.Int64)
	}
	if strings.Contains(r.Header.Get("Range"), ",") {
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", info.Size()))
		writeAPIError(w, http.StatusRequestedRangeNotSatisfiable, "invalid_range", "Only one byte range per request is supported.")
		return
	}

	w.Header().Set("Content-Type", streamContentType(fileName, containerFormat.String, audioCodec.String))
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if contentHash.Valid && contentHash.String != "" {
		w.Header().Set("ETag", "\""+contentHash.String+"\"")
	} else {
		w.Header().Set("ETag", fmt.Sprintf("W/\"%x-%x\"", info.Size(), info.ModTime().UnixNano()))
	}
	http.ServeContent(w, r, filepath.Base(fileName), modTime, source)
}

func streamContentType(fileName, container, codec string) string {
	if value := mime.TypeByExtension(filepath.Ext(fileName)); value != "" {
		return value
	}
	switch strings.ToLower(container) {
	case "flac":
		return "audio/flac"
	case "mp3":
		return "audio/mpeg"
	case "m4a", "m4b", "mp4", "aac":
		return "audio/mp4"
	case "ogg", "oga", "opus":
		return "audio/ogg"
	case "wav", "wave":
		return "audio/wav"
	case "aiff", "aif", "aifc":
		return "audio/aiff"
	}
	switch strings.ToLower(codec) {
	case "flac":
		return "audio/flac"
	case "mp3", "mpeg audio":
		return "audio/mpeg"
	case "aac":
		return "audio/aac"
	case "opus", "vorbis":
		return "audio/ogg"
	case "pcm":
		return "audio/wav"
	}
	return "application/octet-stream"
}

// openConfinedFile uses os.Root so a database path can never escape the
// configured library/artwork directory, even if a path component is swapped
// for a symlink after the initial metadata lookup.
func openConfinedFile(rootPath, relativePath string) (*os.File, error) {
	if rootPath == "" || relativePath == "" {
		return nil, fmt.Errorf("empty media root or relative path")
	}
	clean := filepath.Clean(filepath.FromSlash(relativePath))
	if !filepath.IsLocal(clean) || clean == "." || clean == string(filepath.Separator) {
		return nil, fmt.Errorf("unsafe relative media path")
	}
	rootInfo, err := os.Lstat(rootPath)
	if err != nil {
		return nil, err
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() {
		return nil, fmt.Errorf("media root is not a real directory")
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return nil, err
	}
	openedRootInfo, err := root.Stat(".")
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	if !os.SameFile(rootInfo, openedRootInfo) {
		_ = root.Close()
		return nil, fmt.Errorf("media root changed while it was being opened")
	}
	parts := strings.Split(clean, string(filepath.Separator))
	current := ""
	for index, part := range parts {
		if part == "" || part == "." || part == ".." {
			_ = root.Close()
			return nil, fmt.Errorf("unsafe media path component")
		}
		current = filepath.Join(current, part)
		info, statErr := root.Lstat(current)
		if statErr != nil {
			_ = root.Close()
			return nil, statErr
		}
		if info.Mode()&os.ModeSymlink != 0 {
			_ = root.Close()
			return nil, fmt.Errorf("symbolic links are not served")
		}
		if index < len(parts)-1 && !info.IsDir() {
			_ = root.Close()
			return nil, fmt.Errorf("media path component is not a directory")
		}
	}
	file, err := root.Open(clean)
	_ = root.Close()
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, fmt.Errorf("media path is not a regular file")
	}
	return file, nil
}

func errorsIsPathUnsafe(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "unsafe") ||
		strings.Contains(err.Error(), "symbolic links") ||
		strings.Contains(err.Error(), "not a real directory") ||
		strings.Contains(err.Error(), "not a directory") ||
		strings.Contains(err.Error(), "not a regular file"))
}

func artworkVisibleSQL(alias string) string {
	return "(" +
		"EXISTS (SELECT 1 FROM audio_file_artwork faa JOIN audio_files af ON af.id=faa.audio_file_id " +
		"WHERE faa.artwork_id=" + alias + ".id AND af.scan_status='indexed' AND " + catalogVisibleFile("af") + ") OR " +
		"EXISTS (SELECT 1 FROM release_artwork ra JOIN releases rel ON rel.id=ra.release_id " +
		"WHERE ra.artwork_id=" + alias + ".id AND " + catalogVisibleRelease("rel") + ") OR " +
		"EXISTS (SELECT 1 FROM release_group_artwork rga JOIN release_groups rg ON rg.id=rga.release_group_id " +
		"WHERE rga.artwork_id=" + alias + ".id AND " + catalogVisibleGroup("rg") + "))"
}

func artworkVisibleArgs(userID string) []any {
	return []any{userID, userID, userID, userID, userID, userID}
}

func scanMediaAsset(row interface{ Scan(...any) error }) (mediaAsset, error) {
	var item mediaAsset
	err := row.Scan(&item.ID, &item.SHA256, &item.MIMEType, &item.RelativePath)
	return item, err
}

func (h *Handler) findReleaseArtwork(r *http.Request, releaseID, userID string) (mediaAsset, error) {
	var groupID string
	err := h.db.QueryRowContext(r.Context(),
		"SELECT rel.release_group_id FROM releases rel WHERE rel.id=? AND "+catalogVisibleRelease("rel"),
		releaseID, userID, userID,
	).Scan(&groupID)
	if err != nil {
		return mediaAsset{}, err
	}
	queries := []struct {
		query string
		args  []any
	}{
		{"SELECT a.id,a.sha256,a.mime_type,a.cache_relative_path FROM release_artwork ra " +
			"JOIN artwork_assets a ON a.id=ra.artwork_id WHERE ra.release_id=? ORDER BY ra.position,a.id LIMIT 1",
			[]any{releaseID}},
		{"SELECT a.id,a.sha256,a.mime_type,a.cache_relative_path FROM release_group_artwork rga " +
			"JOIN artwork_assets a ON a.id=rga.artwork_id WHERE rga.release_group_id=? ORDER BY rga.position,a.id LIMIT 1",
			[]any{groupID}},
		{"SELECT a.id,a.sha256,a.mime_type,a.cache_relative_path FROM release_media rm " +
			"JOIN release_tracks rt ON rt.medium_id=rm.id " +
			"JOIN audio_files af ON af.release_track_id=rt.id AND af.scan_status='indexed' " +
			"JOIN audio_file_artwork faa ON faa.audio_file_id=af.id " +
			"JOIN artwork_assets a ON a.id=faa.artwork_id " +
			"WHERE rm.release_id=? AND " + catalogVisibleFile("af") + " " +
			"ORDER BY CASE faa.artwork_type WHEN 'front' THEN 0 ELSE 1 END,faa.position,a.id LIMIT 1",
			append([]any{releaseID}, []any{userID, userID}...)},
	}
	for _, candidate := range queries {
		item, candidateErr := scanMediaAsset(h.db.QueryRowContext(r.Context(), candidate.query, candidate.args...))
		if candidateErr == nil {
			return item, nil
		}
		if candidateErr != sql.ErrNoRows {
			return mediaAsset{}, candidateErr
		}
	}
	return mediaAsset{}, sql.ErrNoRows
}

func (h *Handler) findAlbumGroupArtwork(r *http.Request, groupID, userID string) (mediaAsset, error) {
	var exists int
	err := h.db.QueryRowContext(r.Context(),
		"SELECT EXISTS(SELECT 1 FROM release_groups rg WHERE rg.id=? AND "+catalogVisibleGroup("rg")+")",
		groupID, userID, userID,
	).Scan(&exists)
	if err != nil {
		return mediaAsset{}, err
	}
	if exists == 0 {
		return mediaAsset{}, sql.ErrNoRows
	}
	queries := []struct {
		query string
		args  []any
	}{
		{"SELECT a.id,a.sha256,a.mime_type,a.cache_relative_path FROM release_group_artwork rga " +
			"JOIN artwork_assets a ON a.id=rga.artwork_id WHERE rga.release_group_id=? ORDER BY rga.position,a.id LIMIT 1",
			[]any{groupID}},
		{"SELECT a.id,a.sha256,a.mime_type,a.cache_relative_path FROM releases rel " +
			"JOIN release_artwork ra ON ra.release_id=rel.id JOIN artwork_assets a ON a.id=ra.artwork_id " +
			"WHERE rel.release_group_id=? AND " + catalogVisibleRelease("rel") + " ORDER BY ra.position,a.id LIMIT 1",
			[]any{groupID, userID, userID}},
		{"SELECT a.id,a.sha256,a.mime_type,a.cache_relative_path FROM releases rel " +
			"JOIN release_media rm ON rm.release_id=rel.id JOIN release_tracks rt ON rt.medium_id=rm.id " +
			"JOIN audio_files af ON af.release_track_id=rt.id AND af.scan_status='indexed' " +
			"JOIN audio_file_artwork faa ON faa.audio_file_id=af.id JOIN artwork_assets a ON a.id=faa.artwork_id " +
			"WHERE rel.release_group_id=? AND " + catalogVisibleFile("af") + " " +
			"ORDER BY CASE faa.artwork_type WHEN 'front' THEN 0 ELSE 1 END,faa.position,a.id LIMIT 1",
			[]any{groupID, userID, userID}},
	}
	for _, candidate := range queries {
		item, candidateErr := scanMediaAsset(h.db.QueryRowContext(r.Context(), candidate.query, candidate.args...))
		if candidateErr == nil {
			return item, nil
		}
		if candidateErr != sql.ErrNoRows {
			return mediaAsset{}, candidateErr
		}
	}
	return mediaAsset{}, sql.ErrNoRows
}

func allowedArtworkMIME(value string) bool {
	switch value {
	case "image/jpeg", "image/png", "image/webp":
		return true
	default:
		return false
	}
}

func (h *Handler) serveArtwork(w http.ResponseWriter, r *http.Request, item mediaAsset) {
	if !allowedArtworkMIME(item.MIMEType) {
		writeAPIError(w, http.StatusNotFound, "not_found", "Artwork was not found.")
		return
	}
	file, err := openConfinedFile(h.artworkDir, item.RelativePath)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "not_found", "Artwork is no longer available.")
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		writeAPIError(w, http.StatusNotFound, "not_found", "Artwork is no longer available.")
		return
	}
	w.Header().Set("Content-Type", item.MIMEType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	if item.SHA256 != "" {
		w.Header().Set("ETag", "\""+item.SHA256+"\"")
	}
	http.ServeContent(w, r, "artwork"+artworkExtensionForMIME(item.MIMEType), info.ModTime(), file)
}

func artworkExtensionForMIME(value string) string {
	switch value {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	default:
		return ""
	}
}

func (h *Handler) handleMediaReleaseArtwork(w http.ResponseWriter, r *http.Request) {
	session, ok := h.mediaSession(w, r, false)
	if !ok {
		return
	}
	item, err := h.findReleaseArtwork(r, r.PathValue("releaseId"), session.UserID)
	if err == sql.ErrNoRows {
		writeAPIError(w, http.StatusNotFound, "not_found", "Release artwork was not found.")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "Release artwork could not be loaded.")
		return
	}
	h.serveArtwork(w, r, item)
}

func (h *Handler) handleMediaAlbumGroupArtwork(w http.ResponseWriter, r *http.Request) {
	session, ok := h.mediaSession(w, r, false)
	if !ok {
		return
	}
	item, err := h.findAlbumGroupArtwork(r, r.PathValue("albumGroupId"), session.UserID)
	if err == sql.ErrNoRows {
		writeAPIError(w, http.StatusNotFound, "not_found", "Album group artwork was not found.")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "Album group artwork could not be loaded.")
		return
	}
	h.serveArtwork(w, r, item)
}

func (h *Handler) handleMediaArtwork(w http.ResponseWriter, r *http.Request) {
	session, ok := h.mediaSession(w, r, false)
	if !ok {
		return
	}
	var item mediaAsset
	query := "SELECT a.id,a.sha256,a.mime_type,a.cache_relative_path FROM artwork_assets a WHERE a.id=? AND " + artworkVisibleSQL("a")
	args := append([]any{r.PathValue("artworkId")}, artworkVisibleArgs(session.UserID)...)
	err := h.db.QueryRowContext(r.Context(), query, args...).Scan(&item.ID, &item.SHA256, &item.MIMEType, &item.RelativePath)
	if err == sql.ErrNoRows {
		writeAPIError(w, http.StatusNotFound, "not_found", "Artwork was not found.")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "Artwork could not be loaded.")
		return
	}
	h.serveArtwork(w, r, item)
}
