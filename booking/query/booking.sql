-- name: CreateMeeting :one
INSERT INTO booking.meetings (organizer_id,name,address,starts_at,ends_at,capacity)
VALUES ($1,$2,$3,$4,$5,$6) RETURNING id;
-- name: Publish :one
UPDATE booking.meetings SET status='published', published_at=COALESCE(published_at, now())
WHERE id=$1 AND organizer_id=$2 RETURNING published_at;
-- name: Card :one
SELECT * FROM booking.cards WHERE id=$1 AND (status='published' OR organizer_id=$2);
-- name: List :many
SELECT * FROM booking.cards WHERE status='published' AND starts_at>now()
AND (sqlc.narg(day_start)::timestamptz IS NULL OR starts_at>=sqlc.narg(day_start)::timestamptz AND starts_at<sqlc.narg(day_end)::timestamptz)
ORDER BY starts_at,id;
-- name: LockMeeting :one
SELECT *, (starts_at > now())::boolean AS upcoming FROM booking.meetings WHERE id=$1 FOR UPDATE;
-- name: ExistingBooking :one
SELECT id FROM booking.bookings WHERE meeting_id=$1 AND participant_id=$2;
-- name: CountBooked :one
SELECT count(*) FROM booking.bookings WHERE meeting_id=$1;
-- name: Book :one
INSERT INTO booking.bookings (meeting_id,participant_id) VALUES ($1,$2) RETURNING id;
-- name: Enqueue :exec
INSERT INTO booking.outbox (booking_id) VALUES ($1);
-- name: NextMessage :one
SELECT o.event_id, b.id AS booking_id,b.meeting_id,b.participant_id,m.organizer_id,m.ends_at
FROM booking.outbox o JOIN booking.bookings b ON b.id=o.booking_id JOIN booking.meetings m ON m.id=b.meeting_id
WHERE o.sent_at IS NULL ORDER BY o.event_id LIMIT 1 FOR UPDATE OF o SKIP LOCKED;
-- name: MarkSent :exec
UPDATE booking.outbox SET sent_at=now() WHERE event_id=$1;
