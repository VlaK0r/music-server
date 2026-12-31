-- Deterministic synthetic MusicBrainz/Picard fixture. IDs are test-only UUIDs.
INSERT INTO users(id,username,password_hash,role)
VALUES('00000000-0000-4000-8000-000000000001','fixture-owner','not-a-real-password-hash','owner');
INSERT INTO libraries(id,owner_user_id,name)
VALUES('00000000-0000-4000-8000-000000000002','00000000-0000-4000-8000-000000000001','Fixture Library');
INSERT INTO library_roots(id,library_id,configured_path,display_name)
VALUES('00000000-0000-4000-8000-000000000003','00000000-0000-4000-8000-000000000002','/music','Fixture Music');

INSERT INTO artists(id,musicbrainz_artist_mbid,name,sort_name)
VALUES('00000000-0000-4000-8000-000000000010','aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa','Artist One','One, Artist');
INSERT INTO artists(id,musicbrainz_artist_mbid,name,sort_name)
VALUES('00000000-0000-4000-8000-000000000011','bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb','Guest Artist','Artist, Guest');
INSERT INTO artist_credits(id,display_name,sort_name)
VALUES('00000000-0000-4000-8000-000000000020','Artist One feat. Guest Artist','One, Artist feat. Artist, Guest');
INSERT INTO artist_credit_parts(artist_credit_id,position,artist_id,credited_name,join_phrase)
VALUES('00000000-0000-4000-8000-000000000020',0,'00000000-0000-4000-8000-000000000010','Artist One',' feat. ');
INSERT INTO artist_credit_parts(artist_credit_id,position,artist_id,credited_name,join_phrase)
VALUES('00000000-0000-4000-8000-000000000020',1,'00000000-0000-4000-8000-000000000011','Guest Artist','');

INSERT INTO recordings(id,musicbrainz_recording_mbid,title,artist_credit_id,length_ms)
VALUES('00000000-0000-4000-8000-000000000030','cccccccc-cccc-4ccc-8ccc-cccccccccccc','Shared Recording','00000000-0000-4000-8000-000000000020',201000);

INSERT INTO release_groups(id,musicbrainz_releasegroup_mbid,title,artist_credit_id,primary_type,identity_status)
VALUES('00000000-0000-4000-8000-000000000040','dddddddd-dddd-4ddd-8ddd-dddddddddddd','Example Album','00000000-0000-4000-8000-000000000020','Album','matched');

INSERT INTO releases(id,release_group_id,musicbrainz_release_mbid,title,artist_credit_id,release_date_text,identity_status)
VALUES('00000000-0000-4000-8000-000000000050','00000000-0000-4000-8000-000000000040','eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee','Example Album (Original)','00000000-0000-4000-8000-000000000020','2020','matched');
INSERT INTO releases(id,release_group_id,musicbrainz_release_mbid,title,artist_credit_id,release_date_text,identity_status)
VALUES('00000000-0000-4000-8000-000000000051','00000000-0000-4000-8000-000000000040','ffffffff-ffff-4fff-8fff-ffffffffffff','Example Album (Remaster)','00000000-0000-4000-8000-000000000020','2026-12','matched');

INSERT INTO release_media(id,release_id,position,format,title)
VALUES('00000000-0000-4000-8000-000000000060','00000000-0000-4000-8000-000000000050',1,'CD','Disc 1');
INSERT INTO release_media(id,release_id,position,format,title)
VALUES('00000000-0000-4000-8000-000000000061','00000000-0000-4000-8000-000000000051',1,'CD','Disc 1');
INSERT INTO release_media(id,release_id,position,format,title)
VALUES('00000000-0000-4000-8000-000000000062','00000000-0000-4000-8000-000000000051',2,'CD','Disc 2');

INSERT INTO release_tracks(id,medium_id,musicbrainz_release_track_mbid,recording_id,position,track_number_text,title,artist_credit_id,length_ms)
VALUES('00000000-0000-4000-8000-000000000080','00000000-0000-4000-8000-000000000060','11111111-1111-4111-8111-111111111111','00000000-0000-4000-8000-000000000030',1,'01','Shared Recording','00000000-0000-4000-8000-000000000020',201000);
INSERT INTO release_tracks(id,medium_id,musicbrainz_release_track_mbid,recording_id,position,track_number_text,title,artist_credit_id,length_ms)
VALUES('00000000-0000-4000-8000-000000000090','00000000-0000-4000-8000-000000000061','22222222-2222-4222-8222-222222222222','00000000-0000-4000-8000-000000000030',3,'03','Shared Recording','00000000-0000-4000-8000-000000000020',201000);

INSERT INTO audio_files(id,library_root_id,relative_path,file_name,file_size_bytes,container_format,audio_codec,duration_ms,recording_id,release_track_id)
VALUES('00000000-0000-4000-8000-000000000100','00000000-0000-4000-8000-000000000003','Artist/Album/01.flac','01.flac',123456,'FLAC','FLAC',201000,'00000000-0000-4000-8000-000000000030','00000000-0000-4000-8000-000000000080');
INSERT INTO audio_files(id,library_root_id,relative_path,file_name,file_size_bytes,container_format,audio_codec,duration_ms,recording_id,release_track_id)
VALUES('00000000-0000-4000-8000-000000000101','00000000-0000-4000-8000-000000000003','Remaster/Disc1/03.flac','03.flac',145678,'FLAC','FLAC',201000,'00000000-0000-4000-8000-000000000030','00000000-0000-4000-8000-000000000090');

INSERT INTO file_tags(id,audio_file_id,source_format,source_tag_name,canonical_name,value_text,value_index)
VALUES('00000000-0000-4000-8000-000000000110','00000000-0000-4000-8000-000000000100','Vorbis Comments','MUSICBRAINZ_TRACKID','musicbrainz_recordingid','cccccccc-cccc-4ccc-8ccc-cccccccccccc',0);
INSERT INTO file_tags(id,audio_file_id,source_format,source_tag_name,canonical_name,value_text,value_index)
VALUES('00000000-0000-4000-8000-000000000111','00000000-0000-4000-8000-000000000100','Vorbis Comments','MUSICBRAINZ_RELEASETRACKID','musicbrainz_trackid','11111111-1111-4111-8111-111111111111',0);
INSERT INTO file_tags(id,audio_file_id,source_format,source_tag_name,canonical_name,value_text,value_index)
VALUES('00000000-0000-4000-8000-000000000112','00000000-0000-4000-8000-000000000100','Vorbis Comments','GENRE','genre','Soundtrack',0);
INSERT INTO file_tags(id,audio_file_id,source_format,source_tag_name,canonical_name,value_text,value_index)
VALUES('00000000-0000-4000-8000-000000000113','00000000-0000-4000-8000-000000000100','Vorbis Comments','GENRE','genre','Electronic',1);
INSERT INTO file_tags(id,audio_file_id,source_format,source_tag_name,canonical_name,value_text,value_index)
VALUES('00000000-0000-4000-8000-000000000114','00000000-0000-4000-8000-000000000100','Vorbis Comments','MY_CUSTOM_RATING',NULL,'favourite',0);

INSERT INTO playlists(id,owner_user_id,name,description)
VALUES('00000000-0000-4000-8000-000000000140','00000000-0000-4000-8000-000000000001','Fixture Playlist','Allows repeated tracks');
INSERT INTO playlist_items(id,playlist_id,audio_file_id,position)
VALUES('00000000-0000-4000-8000-000000000141','00000000-0000-4000-8000-000000000140','00000000-0000-4000-8000-000000000100',0);
INSERT INTO playlist_items(id,playlist_id,audio_file_id,position)
VALUES('00000000-0000-4000-8000-000000000142','00000000-0000-4000-8000-000000000140','00000000-0000-4000-8000-000000000100',1);
