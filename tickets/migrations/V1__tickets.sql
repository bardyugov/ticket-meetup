CREATE SCHEMA IF NOT EXISTS tickets;
CREATE TABLE tickets.ticket (
    id uuid PRIMARY KEY,
    booking_id uuid NOT NULL UNIQUE,
    meeting_id uuid NOT NULL,
    participant_id text NOT NULL,
    organizer_id text NOT NULL,
    ends_at timestamptz NOT NULL,
    code text NOT NULL,
    entered_at timestamptz
);
CREATE INDEX ticket_meeting ON tickets.ticket(meeting_id, entered_at, id);
