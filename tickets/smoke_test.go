package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"image"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
)

func TestCourseworkSmoke(t *testing.T) {
	booking, tickets := os.Getenv("SMOKE_BOOKING"), os.Getenv("SMOKE_TICKETS")
	if booking == "" || tickets == "" {
		t.Skip("requires running Compose stack")
	}
	client := &http.Client{Timeout: 5 * time.Second}
	request := func(method, url, token string, payload any) (int, []byte, error) {
		var body io.Reader
		if payload != nil {
			data, err := json.Marshal(payload)
			if err != nil {
				return 0, nil, err
			}
			body = bytes.NewReader(data)
		}
		req, err := http.NewRequest(method, url, body)
		if err != nil {
			return 0, nil, err
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := client.Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		return res.StatusCode, data, err
	}
	must := func(method, path, token string, payload any, want int) []byte {
		t.Helper()
		status, data, err := request(method, path, token, payload)
		if err != nil || status != want {
			t.Fatalf("%s %s: status %d, want %d, body %q, err %v", method, path, status, want, data, err)
		}
		return data
	}
	field := func(data []byte, name string) string {
		t.Helper()
		var values map[string]string
		if err := json.Unmarshal(data, &values); err != nil || values[name] == "" {
			t.Fatalf("missing %s: %s (%v)", name, data, err)
		}
		return values[name]
	}
	const organizer = "demo-organizer"
	starts := time.Now().UTC().Add(time.Hour)
	event := map[string]any{"name": "Встреча для сквозного теста", "address": "Екатеринбург", "starts_at": starts, "ends_at": starts.Add(time.Hour), "capacity": 1}
	id := field(must("POST", booking+"/events", organizer, event, 201), "id")
	meeting := booking + "/events/" + id
	must("GET", meeting, "", nil, 404)
	must("POST", meeting+"/publish", organizer, nil, 200)
	must("GET", meeting, "", nil, 200)

	type outcome struct {
		token  string
		status int
		data   []byte
		err    error
	}
	compete := func(path string, tokens []string, payload any) []outcome {
		var wg sync.WaitGroup
		results := make([]outcome, len(tokens))
		for i, token := range tokens {
			wg.Add(1)
			go func() {
				defer wg.Done()
				code, data, err := request("POST", path, token, payload)
				results[i] = outcome{token, code, data, err}
			}()
		}
		wg.Wait()
		return results
	}
	results := compete(meeting+"/bookings", []string{"demo-participant", "demo-guest2"}, nil)
	var winner, loser, bookingID string
	for _, r := range results {
		switch {
		case r.err == nil && r.status == 201:
			winner, bookingID = r.token, field(r.data, "booking_id")
		case r.err == nil && r.status == 409:
			loser = r.token
		default:
			t.Fatalf("unexpected booking response: %+v", r)
		}
	}
	if winner == "" || loser == "" {
		t.Fatalf("expected exactly one booking: %+v", results)
	}
	if dup := field(must("POST", meeting+"/bookings", winner, nil, 200), "booking_id"); dup != bookingID {
		t.Fatal("booking retry produced a different id")
	}

	url := tickets + "/bookings/" + bookingID + "/ticket"
	var png []byte
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		status, data, err := request("GET", url, winner, nil)
		if err == nil && status == 200 {
			png = data
			break
		}
		if err != nil || status != 404 {
			t.Fatalf("unexpected ticket status %d %v %s", status, err, data)
		}
		time.Sleep(200 * time.Millisecond)
	}
	if len(png) == 0 {
		t.Fatal("ticket was not issued within 10s")
	}
	must("GET", url, loser, nil, 404)
	decoded, _, err := image.Decode(bytes.NewReader(png))
	if err != nil {
		t.Fatal(err)
	}
	bitmap, err := gozxing.NewBinaryBitmapFromImage(decoded)
	if err != nil {
		t.Fatal(err)
	}
	qr, err := qrcode.NewQRCodeReader().Decode(bitmap, nil)
	if err != nil {
		t.Fatal(err)
	}
	code := qr.GetText()
	if changed := strings.Replace(code, id, "00000000-0000-0000-0000-000000000000", 1); changed == code {
		t.Fatal("meeting ID missing from code")
	} else if result := field(must("POST", tickets+"/scan", "demo-controller", map[string]string{"meeting_id": id, "code": changed}, 200), "result"); result != "invalid" {
		t.Fatalf("tampered QR result: %s", result)
	}
	scans := compete(tickets+"/scan", []string{"demo-controller", "demo-controller"}, map[string]string{"meeting_id": id, "code": code})
	counts := map[string]int{}
	for _, r := range scans {
		if r.status != 200 || r.err != nil {
			t.Fatalf("scan failed: %+v", r)
		}
		counts[field(r.data, "result")]++
	}
	if counts["allowed"] != 1 || counts["already_used"] != 1 {
		t.Fatalf("scan results: %v", counts)
	}

	report := tickets + "/events/" + id + "/report"
	var summary struct{ Issued, Entered, Unused int }
	if data := must("GET", report, organizer, nil, 200); json.Unmarshal(data, &summary) != nil || summary.Issued != 1 || summary.Entered != 1 || summary.Unused != 0 {
		t.Fatalf("unexpected attendance report: %s", data)
	}
	entries, err := csv.NewReader(bytes.NewReader(must("GET", report+".csv", organizer, nil, 200))).ReadAll()
	if err != nil || len(entries) != 2 || strings.Join(entries[0], ",") != "ticket_id,entered_at" {
		t.Fatal(fmt.Errorf("bad CSV: %v, %w", entries, err))
	}
}
