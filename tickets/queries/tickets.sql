-- name: InsertTicket :exec
INSERT INTO tickets.ticket(id,booking_id,meeting_id,participant_id,organizer_id,ends_at,code)
VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(booking_id) DO NOTHING;

-- name: TicketExists :one
SELECT EXISTS(SELECT 1 FROM tickets.ticket WHERE booking_id=$1);

-- name: OwnerCode :one
SELECT code FROM tickets.ticket WHERE booking_id=$1 AND participant_id=$2;

-- name: Redeem :execrows
UPDATE tickets.ticket SET entered_at=clock_timestamp()
WHERE id=$1 AND code=$2 AND meeting_id=$3 AND ends_at>clock_timestamp() AND entered_at IS NULL;

-- name: ScanFailure :one
SELECT CASE WHEN ends_at<=clock_timestamp() THEN 'expired' WHEN entered_at IS NOT NULL THEN 'already_used' ELSE 'invalid' END::text AS result
FROM tickets.ticket WHERE id=$1 AND code=$2;

-- name: Summary :one
SELECT count(*) AS issued, count(entered_at) AS entered, count(*)-count(entered_at) AS unused,
coalesce(min(organizer_id),'')::text AS organizer_id FROM tickets.ticket WHERE meeting_id=$1;

-- name: Entries :many
SELECT id,entered_at FROM tickets.ticket WHERE meeting_id=$1 AND entered_at IS NOT NULL ORDER BY entered_at,id;
