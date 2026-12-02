package main

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/segmentio/kafka-go"
	"log"
	"ticket-meetup/tickets/internal/db"
	"time"
)

type confirmed struct {
	Event       uuid.UUID `json:"event_id"`
	Booking     uuid.UUID `json:"booking_id"`
	Meeting     uuid.UUID `json:"meeting_id"`
	Participant string    `json:"participant_id"`
	Organizer   string    `json:"organizer_id"`
	Ends        time.Time `json:"ends_at"`
}

func (s *service) issue(ctx context.Context, data []byte) error {
	var e confirmed
	if err := json.Unmarshal(data, &e); err != nil {
		return err
	}
	if e.Event == uuid.Nil || e.Booking == uuid.Nil || e.Meeting == uuid.Nil || e.Participant == "" || e.Organizer == "" || e.Ends.IsZero() {
		return errors.New("missing booking event field")
	}
	exists, err := s.q.TicketExists(ctx, e.Booking)
	if err != nil || exists {
		return err
	}
	id := uuid.New()
	code, err := s.v.sign(ctx, id, e.Meeting, e.Ends)
	if err != nil {
		return err
	}
	return s.q.InsertTicket(ctx, db.InsertTicketParams{ID: id, BookingID: e.Booking, MeetingID: e.Meeting, ParticipantID: e.Participant, OrganizerID: e.Organizer, EndsAt: pgtype.Timestamptz{Time: e.Ends, Valid: true}, Code: code})
}
func retry(ctx context.Context, operation func() error) bool {
	for ctx.Err() == nil {
		if err := operation(); err == nil {
			return true
		} else if ctx.Err() == nil {
			log.Printf("ticket consumer retry: %v", err)
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(time.Second):
		}
	}
	return false
}
func (s *service) consume(ctx context.Context, r *kafka.Reader) {
	defer r.Close()
	for ctx.Err() == nil {
		var msg kafka.Message
		if !retry(ctx, func() error { var err error; msg, err = r.FetchMessage(ctx); return err }) {
			return
		}
		if !retry(ctx, func() error { return s.issue(ctx, msg.Value) }) {
			return
		}
		if !retry(ctx, func() error { return r.CommitMessages(ctx, msg) }) {
			return
		}
	}
}
