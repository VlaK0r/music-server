-- Stable identity for reusable ordered artist credits.
ALTER TABLE artist_credits
  ADD COLUMN identity_key TEXT;

CREATE UNIQUE INDEX ux_artist_credits_identity_key
  ON artist_credits(identity_key)
  WHERE identity_key IS NOT NULL;
