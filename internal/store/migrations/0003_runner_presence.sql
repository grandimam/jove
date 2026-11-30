-- Set while the runner has a poll open, so an idle runner counts as online
-- without writing a heartbeat, and a crashed one goes offline as soon as its
-- connection drops.
ALTER TABLE runners ADD COLUMN polling_since INTEGER;
