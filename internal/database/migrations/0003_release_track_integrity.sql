-- Prevent changing a Release Track's Recording when indexed files already refer to it.
CREATE TRIGGER trg_release_track_recording_update
BEFORE UPDATE OF recording_id ON release_tracks
WHEN NEW.recording_id IS NOT NULL
 AND EXISTS (
   SELECT 1
   FROM audio_files
   WHERE release_track_id = NEW.id
     AND recording_id IS NOT NULL
     AND recording_id <> NEW.recording_id
 )
BEGIN
  SELECT RAISE(ABORT,'Release Track Recording conflicts with indexed audio file Recording');
END;
