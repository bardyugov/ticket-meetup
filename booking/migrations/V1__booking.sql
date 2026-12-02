CREATE SCHEMA IF NOT EXISTS booking;
CREATE TABLE booking.meetings (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 organizer_id text NOT NULL, name text NOT NULL, address text NOT NULL,
 starts_at timestamptz NOT NULL, ends_at timestamptz NOT NULL CHECK (ends_at > starts_at),
 capacity integer NOT NULL CHECK (capacity > 0),
 status text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','published')),
 published_at timestamptz
);
CREATE INDEX meetings_listing ON booking.meetings(starts_at,id) WHERE status='published';
CREATE TABLE booking.bookings (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), meeting_id uuid NOT NULL REFERENCES booking.meetings,
 participant_id text NOT NULL, UNIQUE(meeting_id,participant_id)
);
CREATE TABLE booking.outbox (
 event_id uuid PRIMARY KEY DEFAULT gen_random_uuid(), booking_id uuid NOT NULL UNIQUE REFERENCES booking.bookings,
 sent_at timestamptz
);
CREATE INDEX outbox_pending ON booking.outbox(event_id) WHERE sent_at IS NULL;
CREATE VIEW booking.cards AS
 SELECT m.*, (m.capacity - (SELECT count(*) FROM booking.bookings b WHERE b.meeting_id=m.id))::int AS remaining
 FROM booking.meetings m;
