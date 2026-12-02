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

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/segmentio/kafka-go"
	"ticket-meetup/tickets/internal/db"
)

type actor struct {
	ID   string `json:"id"`
	Role string `json:"role"`
}

type service struct {
	q          *db.Queries
	v          *transit
	client     *http.Client
	bookingURL string
	tokens     map[string]actor
}

func (s *service) identity(c *gin.Context, role string) (actor, bool) {
	scheme, token, _ := strings.Cut(c.GetHeader("Authorization"), " ")
	a, ok := s.tokens[token]
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		c.Header("WWW-Authenticate", "Bearer")
		c.JSON(http.StatusUnauthorized, gin.H{"error": "valid bearer token required"})
		return actor{}, false
	}
	if a.Role != role {
		c.JSON(http.StatusForbidden, gin.H{"error": "access denied"})
		return actor{}, false
	}
	return a, true
}

func failure(c *gin.Context, err error) {
	log.Print(err)
	c.JSON(http.StatusServiceUnavailable, gin.H{"error": "service unavailable"})
}

func (s *service) router(pool *pgxpool.Pool) *gin.Engine {
	r := gin.New()
	r.Use(gin.Recovery())
	r.SetTrustedProxies(nil)
	r.GET("/health", func(c *gin.Context) {
		if err := pool.Ping(c.Request.Context()); err != nil {
			failure(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	r.GET("/bookings/:id/ticket", s.ticket)
	r.POST("/scan", s.scan)
	r.GET("/events/:id/report", s.report)
	r.GET("/events/:id/report.csv", s.report)
	r.GET("/controller", func(c *gin.Context) { renderPage(c, "controller", "") })
	r.GET("/organizer/:id", func(c *gin.Context) { renderPage(c, "organizer", c.Param("id")) })
	return r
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
	client := &http.Client{Timeout: 5 * time.Second}
	vaultAddr, tokenFile := os.Getenv("VAULT_ADDR"), os.Getenv("VAULT_TOKEN_FILE")
	bookingURL, brokers := os.Getenv("BOOKING_URL"), os.Getenv("KAFKA_BROKERS")
	if vaultAddr == "" || tokenFile == "" || bookingURL == "" || brokers == "" {
		log.Fatal("VAULT_ADDR, VAULT_TOKEN_FILE, BOOKING_URL and KAFKA_BROKERS are required")
	}
	s := &service{q: db.New(pool), v: &transit{address: vaultAddr, tokenFile: tokenFile, client: client}, client: client, bookingURL: strings.TrimRight(bookingURL, "/"), tokens: tokens}
	reader := kafka.NewReader(kafka.ReaderConfig{
		Brokers: strings.Split(brokers, ","), GroupID: "tickets-v1", Topic: "booking.confirmed.v1", StartOffset: kafka.FirstOffset,
	})
	done := make(chan struct{})
	go func() { defer close(done); s.consume(ctx, reader) }()
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	server := &http.Server{Addr: ":" + port, Handler: s.router(pool), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Print(err)
			stop()
		}
	}()
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdown); err != nil {
		log.Print(err)
	}
	<-done
}
