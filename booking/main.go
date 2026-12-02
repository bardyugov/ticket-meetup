package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/segmentio/kafka-go"
	"ticket-meetup/booking/internal/db"
)

type actor struct {
	ID   string `json:"id"`
	Role string `json:"role"`
}
type service struct {
	pool   *pgxpool.Pool
	tokens map[string]actor
	venue  *time.Location
}

func (s service) identity(c *gin.Context, role string) (actor, bool) {
	header := c.GetHeader("Authorization")
	if header == "" && role == "" {
		return actor{}, true
	}
	scheme, token, _ := strings.Cut(header, " ")
	a, ok := s.tokens[token]
	if !strings.EqualFold(scheme, "Bearer") || !ok {
		c.JSON(401, gin.H{"error": "invalid credentials"})
		return actor{}, false
	}
	if role != "" && role != a.Role {
		c.JSON(403, gin.H{"error": "role forbidden"})
		return actor{}, false
	}
	return a, true
}
func failure(c *gin.Context, err error) {
	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(404, gin.H{"error": "meeting not found"})
		return
	}
	log.Printf("database operation: %v", err)
	c.JSON(500, gin.H{"error": "database operation failed"})
}
func meetingID(c *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		failure(c, pgx.ErrNoRows)
	}
	return id, err == nil
}
func timestamp(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

type draft struct {
	Name     string    `json:"name"`
	Address  string    `json:"address"`
	StartsAt time.Time `json:"starts_at"`
	EndsAt   time.Time `json:"ends_at"`
	Capacity int32     `json:"capacity"`
}

func (d draft) invalid(now time.Time) string {
	switch {
	case strings.TrimSpace(d.Name) == "":
		return "name"
	case strings.TrimSpace(d.Address) == "":
		return "address"
	case !d.StartsAt.After(now):
		return "starts_at"
	case !d.EndsAt.After(d.StartsAt):
		return "ends_at"
	case d.Capacity < 1:
		return "capacity"
	}
	return ""
}
func (s service) create(c *gin.Context) {
	a, ok := s.identity(c, "organizer")
	if !ok {
		return
	}
	var d draft
	if err := c.ShouldBindJSON(&d); err != nil {
		c.JSON(400, gin.H{"error": "invalid meeting JSON"})
		return
	}
	if field := d.invalid(time.Now()); field != "" {
		c.JSON(400, gin.H{"field": field})
		return
	}
	id, err := db.New(s.pool).CreateMeeting(c.Request.Context(), db.CreateMeetingParams{OrganizerID: a.ID, Name: d.Name, Address: d.Address, StartsAt: timestamp(d.StartsAt), EndsAt: timestamp(d.EndsAt), Capacity: d.Capacity})
	if err != nil {
		failure(c, err)
		return
	}
	c.JSON(201, gin.H{"id": id})
}
func (s service) publish(c *gin.Context) {
	a, ok := s.identity(c, "organizer")
	if !ok {
		return
	}
	id, ok := meetingID(c)
	if !ok {
		return
	}
	published, err := db.New(s.pool).Publish(c.Request.Context(), db.PublishParams{ID: id, OrganizerID: a.ID})
	if err != nil {
		failure(c, err)
		return
	}
	c.JSON(200, gin.H{"id": id, "published_at": published})
}
func (s service) list(c *gin.Context) {
	if _, ok := s.identity(c, ""); !ok {
		return
	}
	var params db.ListParams
	if date, ok := c.GetQuery("date"); ok || c.Request.URL.Query().Has("date") {
		start, err := time.ParseInLocation(time.DateOnly, date, s.venue)
		if err != nil {
			c.JSON(400, gin.H{"field": "date"})
			return
		}
		params.DayStart = timestamp(start)
		params.DayEnd = timestamp(start.AddDate(0, 0, 1))
	}
	rows, err := db.New(s.pool).List(c.Request.Context(), params)
	if err != nil {
		failure(c, err)
		return
	}
	c.JSON(200, rows)
}
func (s service) card(c *gin.Context) {
	a, ok := s.identity(c, "")
	if !ok {
		return
	}
	id, ok := meetingID(c)
	if !ok {
		return
	}
	var owner string
	if a.Role == "organizer" {
		owner = a.ID
	}
	row, err := db.New(s.pool).Card(c.Request.Context(), db.CardParams{ID: id, OrganizerID: owner})
	if err != nil {
		failure(c, err)
		return
	}
	c.JSON(200, row)
}
func (s service) book(c *gin.Context) {
	a, ok := s.identity(c, "participant")
	if !ok {
		return
	}
	id, ok := meetingID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		failure(c, err)
		return
	}
	defer tx.Rollback(ctx)
	q := db.New(tx)
	m, err := q.LockMeeting(ctx, id)
	if err != nil {
		failure(c, err)
		return
	}
	if m.Status != "published" {
		failure(c, pgx.ErrNoRows)
		return
	}
	booking, err := q.ExistingBooking(ctx, db.ExistingBookingParams{MeetingID: id, ParticipantID: a.ID})
	if err == nil {
		c.JSON(200, gin.H{"booking_id": booking})
		return
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		failure(c, err)
		return
	}
	if !m.Upcoming {
		c.JSON(409, gin.H{"error": "booking closed"})
		return
	}
	count, err := q.CountBooked(ctx, id)
	if err != nil {
		failure(c, err)
		return
	}
	if count >= int64(m.Capacity) {
		c.JSON(409, gin.H{"error": "meeting full"})
		return
	}
	booking, err = q.Book(ctx, db.BookParams{MeetingID: id, ParticipantID: a.ID})
	if err == nil {
		err = q.Enqueue(ctx, booking)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		failure(c, err)
		return
	}
	c.JSON(201, gin.H{"booking_id": booking})
}
func (s service) router() *gin.Engine {
	r := gin.New()
	r.Use(gin.Recovery())
	r.GET("/health", func(c *gin.Context) {
		if err := s.pool.Ping(c.Request.Context()); err != nil {
			c.Status(503)
			return
		}
		c.JSON(200, gin.H{"status": "ok"})
	})
	r.POST("/events", s.create)
	r.POST("/events/:id/publish", s.publish)
	r.GET("/events", s.list)
	r.GET("/events/:id", s.card)
	r.POST("/events/:id/bookings", s.book)
	return r
}

type publisher interface {
	WriteMessages(context.Context, ...kafka.Message) error
}

func (s service) relayOne(ctx context.Context, w publisher) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	q := db.New(tx)
	row, err := q.NextMessage(ctx)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(row)
	if err != nil {
		return err
	}
	if err = w.WriteMessages(ctx, kafka.Message{Key: []byte(row.BookingID.String()), Value: payload}); err != nil {
		return err
	}
	if err = q.MarkSent(ctx, row.EventID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (s service) relay(ctx context.Context, w publisher) {
	for ctx.Err() == nil {
		attempt, cancel := context.WithTimeout(ctx, 8*time.Second)
		err := s.relayOne(attempt, w)
		cancel()
		if err == nil {
			continue
		}
		if !errors.Is(err, pgx.ErrNoRows) && ctx.Err() == nil {
			log.Printf("outbox: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var tokens map[string]actor
	if err := json.Unmarshal([]byte(os.Getenv("AUTH_TOKENS")), &tokens); err != nil || len(tokens) == 0 {
		log.Fatal("AUTH_TOKENS must contain credentials")
	}
	for token, a := range tokens {
		if token == "" || a.ID == "" || (a.Role != "organizer" && a.Role != "participant" && a.Role != "controller") {
			log.Fatal("invalid AUTH_TOKENS entry")
		}
	}
	pool, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()
	venue, err := time.LoadLocation("Asia/Yekaterinburg")
	if err != nil {
		log.Fatal(err)
	}
	s := service{pool, tokens, venue}
	brokers := os.Getenv("KAFKA_BROKERS")
	if brokers == "" {
		log.Fatal("missing KAFKA_BROKERS")
	}
	writer := &kafka.Writer{Addr: kafka.TCP(strings.Split(brokers, ",")...), Topic: "booking.confirmed.v1", Balancer: &kafka.Hash{}, RequiredAcks: kafka.RequireAll, BatchSize: 1, MaxAttempts: 1, WriteTimeout: 5 * time.Second}
	defer writer.Close()
	done := make(chan struct{})
	go func() { defer close(done); s.relay(ctx, writer) }()
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	server := http.Server{Addr: ":" + port, Handler: s.router(), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Print(err)
			stop()
		}
	}()
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	server.Shutdown(shutdown)
	<-done
}
