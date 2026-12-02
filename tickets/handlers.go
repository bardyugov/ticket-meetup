package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/skip2/go-qrcode"
	"ticket-meetup/tickets/internal/db"
)

func requestID(c *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
	}
	return id, err == nil
}

func (s *service) ticket(c *gin.Context) {
	a, ok := s.identity(c, "participant")
	if !ok {
		return
	}
	id, ok := requestID(c)
	if !ok {
		return
	}
	code, err := s.q.OwnerCode(c.Request.Context(), db.OwnerCodeParams{BookingID: id, ParticipantID: a.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "ticket not found"})
		return
	}
	if err != nil {
		failure(c, err)
		return
	}
	png, err := qrcode.Encode(code, qrcode.Medium, 400)
	if err != nil {
		failure(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "image/png", png)
}

func (s *service) scan(c *gin.Context) {
	if _, ok := s.identity(c, "controller"); !ok {
		return
	}
	var body struct {
		Meeting uuid.UUID `json:"meeting_id"`
		Code    string    `json:"code"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if err := c.ShouldBindJSON(&body); err != nil || body.Meeting == uuid.Nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "meeting_id and code required"})
		return
	}
	ctx := c.Request.Context()
	id, meeting, ends, err := s.v.verify(ctx, body.Code)
	if err != nil && !errors.Is(err, invalidCode) {
		failure(c, err)
		return
	}
	result := "invalid"
	switch {
	case err != nil:
	case meeting != body.Meeting:
		result = "wrong_meeting"
	case !time.Now().Before(ends):
		result = "expired"
	default:
		count, err := s.q.Redeem(ctx, db.RedeemParams{ID: id, Code: body.Code, MeetingID: meeting})
		if err != nil {
			failure(c, err)
			return
		}
		if count == 1 {
			result = "allowed"
		} else {
			state, err := s.q.ScanFailure(ctx, db.ScanFailureParams{ID: id, Code: body.Code})
			if err == nil {
				result = state
			} else if !errors.Is(err, pgx.ErrNoRows) {
				failure(c, err)
				return
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{"result": result})
}

func (s *service) report(c *gin.Context) {
	a, ok := s.identity(c, "organizer")
	if !ok {
		return
	}
	id, ok := requestID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.bookingURL+"/events/"+id.String(), nil)
	if err != nil {
		failure(c, err)
		return
	}
	request.Header.Set("Authorization", c.GetHeader("Authorization"))
	response, err := s.client.Do(request)
	if err != nil {
		failure(c, err)
		return
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		c.JSON(http.StatusNotFound, gin.H{"error": "event not found"})
		return
	}
	if response.StatusCode != http.StatusOK {
		failure(c, fmt.Errorf("booking returned %d", response.StatusCode))
		return
	}
	var meeting struct {
		Name      string `json:"name"`
		Organizer string `json:"organizer_id"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 65536)).Decode(&meeting); err != nil {
		failure(c, err)
		return
	}
	if meeting.Organizer != a.ID {
		c.JSON(http.StatusForbidden, gin.H{"error": "access denied"})
		return
	}
	c.Header("Cache-Control", "no-store")
	if !strings.HasSuffix(c.FullPath(), ".csv") {
		stats, err := s.q.Summary(ctx, id)
		if err != nil {
			failure(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"name": meeting.Name, "issued": stats.Issued, "entered": stats.Entered, "unused": stats.Issued - stats.Entered})
		return
	}
	entries, err := s.q.Entries(ctx, id)
	if err != nil {
		failure(c, err)
		return
	}
	var output bytes.Buffer
	writer := csv.NewWriter(&output)
	writer.Write([]string{"ticket_id", "entered_at"})
	for _, entry := range entries {
		writer.Write([]string{entry.ID.String(), entry.EnteredAt.Time.UTC().Format(time.RFC3339Nano)})
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		failure(c, err)
		return
	}
	c.Header("Content-Disposition", `attachment; filename="attendance.csv"`)
	c.Data(http.StatusOK, "text/csv; charset=utf-8", output.Bytes())
}
