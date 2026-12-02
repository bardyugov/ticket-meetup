package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
)

type subject struct {
	id         string
	role       string
	department string
	clearance  int
}

type ticket struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Owner       string `json:"owner"`
	Department  string `json:"department"`
	Sensitivity int    `json:"sensitivity"`
	Status      string `json:"status"`
}

var subjects = map[string]subject{
	"anna":  {id: "anna", role: "employee", department: "operations", clearance: 1},
	"boris": {id: "boris", role: "employee", department: "finance", clearance: 1},
	"ivan":  {id: "ivan", role: "employee", department: "operations", clearance: 1},
	"maria": {id: "maria", role: "manager", department: "operations", clearance: 1},
	"nina":  {id: "nina", role: "manager", department: "finance", clearance: 1},
	"pavel": {id: "pavel", role: "manager", department: "operations", clearance: 2},
	"oleg":  {id: "oleg", role: "auditor", department: "audit", clearance: 2},
}

type action string

const (
	readTicket    action = "read"
	approveTicket action = "approve"
)

func allowed(actor subject, operation action, resource ticket, now time.Time) bool {
	if actor.clearance < resource.Sensitivity {
		return false
	}
	sameDepartment := actor.department == resource.Department
	switch operation {
	case readTicket:
		switch actor.role {
		case "employee":
			return sameDepartment && actor.id == resource.Owner
		case "manager":
			return sameDepartment
		case "auditor":
			return resource.Status == "approved"
		}
	case approveTicket:
		utc := now.UTC()
		weekday := utc.Weekday()
		return actor.role == "manager" && sameDepartment && resource.Status == "pending" &&
			weekday >= time.Monday && weekday <= time.Friday && utc.Hour() >= 9 && utc.Hour() < 18
	}
	return false
}

func parseAuthTokens(raw string) (map[string]subject, error) {
	var configured map[string]string
	if err := json.Unmarshal([]byte(raw), &configured); err != nil || len(configured) == 0 {
		return nil, fmt.Errorf("AUTH_TOKENS must be a nonempty JSON object mapping usernames to tokens")
	}
	identities := make(map[string]subject, len(configured))
	for username, token := range configured {
		actor, known := subjects[username]
		if !known {
			return nil, fmt.Errorf("unknown username in AUTH_TOKENS: %q", username)
		}
		if token == "" || strings.IndexFunc(token, unicode.IsSpace) >= 0 {
			return nil, fmt.Errorf("AUTH_TOKENS contains an empty token or whitespace for %q", username)
		}
		if _, duplicate := identities[token]; duplicate {
			return nil, fmt.Errorf("AUTH_TOKENS contains a duplicate token")
		}
		identities[token] = actor
	}
	return identities, nil
}

func newRouter(identities map[string]subject, now func() time.Time) http.Handler {
	router := gin.New()
	router.Use(gin.Recovery())
	router.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	// ponytail: demo data resets on restart. Persist tickets if approval history must survive.
	tickets := map[string]ticket{
		"1": {ID: "1", Title: "Equipment request", Owner: "anna", Department: "operations", Sensitivity: 1, Status: "pending"},
		"2": {ID: "2", Title: "Travel request", Owner: "boris", Department: "finance", Sensitivity: 1, Status: "approved"},
		"3": {ID: "3", Title: "Supplier review", Owner: "anna", Department: "operations", Sensitivity: 2, Status: "pending"},
	}
	var ticketsMu sync.Mutex
	handle := func(operation action) gin.HandlerFunc {
		return func(c *gin.Context) {
			scheme, token, _ := strings.Cut(c.GetHeader("Authorization"), " ")
			actor, known := identities[token]
			if !strings.EqualFold(scheme, "Bearer") || !known {
				c.Header("WWW-Authenticate", "Bearer")
				c.JSON(http.StatusUnauthorized, gin.H{"error": "valid bearer token required"})
				return
			}

			ticketsMu.Lock()
			id := c.Param("id")
			resource, exists := tickets[id]
			permitted := exists && allowed(actor, operation, resource, now())
			if permitted && operation == approveTicket {
				resource.Status = "approved"
				tickets[id] = resource
			}
			ticketsMu.Unlock()
			switch {
			case !exists:
				c.JSON(http.StatusNotFound, gin.H{"error": "ticket not found"})
			case !permitted:
				c.JSON(http.StatusForbidden, gin.H{"error": "access denied"})
			default:
				c.JSON(http.StatusOK, resource)
			}
		}
	}
	router.GET("/tickets/:id", handle(readTicket))
	router.POST("/tickets/:id/approve", handle(approveTicket))
	return router
}

func main() {
	identities, err := parseAuthTokens(os.Getenv("AUTH_TOKENS"))
	if err != nil {
		log.Fatal(err)
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	log.Fatal(http.ListenAndServe(":"+port, newRouter(identities, time.Now)))
}
