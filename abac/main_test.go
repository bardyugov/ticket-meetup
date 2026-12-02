package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestTicketPolicy(t *testing.T) {
	workTime := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	afterHours := workTime.Add(9 * time.Hour)
	tests := []struct {
		name   string
		method string
		path   string
		token  string
		at     time.Time
		want   int
	}{
		{"employee owns ticket", "GET", "/tickets/1", "token-anna", workTime, 200},
		{"employee in same department is not owner", "GET", "/tickets/1", "token-ivan", workTime, 403},
		{"employee in another department", "GET", "/tickets/1", "token-boris", workTime, 403},
		{"spoofed request attributes ignored", "GET", "/tickets/1?role=manager&owner=boris", "token-boris", workTime, 403},
		{"manager in same department", "GET", "/tickets/1", "token-maria", workTime, 200},
		{"manager in another department", "GET", "/tickets/1", "token-nina", workTime, 403},
		{"manager with clearance", "GET", "/tickets/3", "token-pavel", workTime, 200},
		{"manager without clearance", "GET", "/tickets/3", "token-maria", workTime, 403},
		{"approved ticket for auditor", "GET", "/tickets/2", "token-oleg", workTime, 200},
		{"pending ticket for auditor", "GET", "/tickets/1", "token-oleg", workTime, 403},
		{"approve on weekday during business hours", "POST", "/tickets/1/approve", "token-maria", workTime, 200},
		{"deny after business hours", "POST", "/tickets/1/approve", "token-maria", afterHours, 403},
		{"deny on weekend", "POST", "/tickets/1/approve", "token-maria", workTime.AddDate(0, 0, 2), 403},
		{"deny employee approval", "POST", "/tickets/1/approve", "token-anna", workTime, 403},
		{"missing token", "GET", "/tickets/1", "", workTime, 401},
		{"unknown token", "GET", "/tickets/1", "unknown", workTime, 401},
		{"missing ticket", "GET", "/tickets/42", "token-anna", workTime, 404},
	}
	identities, err := parseAuthTokens(`{"anna":"token-anna","boris":"token-boris","ivan":"token-ivan","maria":"token-maria","nina":"token-nina","pavel":"token-pavel","oleg":"token-oleg"}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router := newRouter(identities, func() time.Time { return tt.at })
			request := httptest.NewRequest(tt.method, tt.path, nil)
			if tt.token != "" {
				request.Header.Set("Authorization", "Bearer "+tt.token)
			}
			request.Header.Set("X-Role", "manager")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != tt.want {
				t.Fatalf("got status %d, want %d, response %s", response.Code, tt.want, response.Body.String())
			}
		})
	}
}

func TestApprovalChangesTicketStatus(t *testing.T) {
	identities, err := parseAuthTokens(`{"maria":"token-maria","oleg":"token-oleg"}`)
	if err != nil {
		t.Fatal(err)
	}
	router := newRouter(identities, func() time.Time {
		return time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	})
	for _, step := range []struct {
		method string
		path   string
		token  string
		status int
	}{
		{http.MethodPost, "/tickets/1/approve", "token-maria", 200},
		{http.MethodPost, "/tickets/1/approve", "token-maria", 403},
		{http.MethodGet, "/tickets/1", "token-oleg", 200},
	} {
		request := httptest.NewRequest(step.method, step.path, nil)
		request.Header.Set("Authorization", "Bearer "+step.token)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != step.status {
			t.Fatalf("%s %s: got %d, want %d", step.method, step.path, response.Code, step.status)
		}
	}
}
