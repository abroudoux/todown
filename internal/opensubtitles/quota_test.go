package opensubtitles

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestQuotaErrorUsesResetTime(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(406)
		w.Write([]byte(`{"requests":21,"remaining":-1,"message":"You have downloaded your allowed 20 subtitles for 24h.","reset_time":"07 hours and 23 minutes","reset_time_utc":"2026-11-21T13:03:16.000Z"}`))
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), APIKey: "k", base: srv.URL}
	_, err := c.Download(Subtitle{FileID: 1})
	var q *QuotaError
	if !errors.As(err, &q) {
		t.Fatalf("erreur %v, attendu *QuotaError", err)
	}
	if want := time.Date(2026, 11, 21, 13, 3, 16, 0, time.UTC); !q.ResetAt.Equal(want) {
		t.Fatalf("ResetAt = %v, attendu %v", q.ResetAt, want)
	}
}

func TestTooManyRequestsRetriesSoon(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), APIKey: "k", base: srv.URL}
	_, err := c.Download(Subtitle{FileID: 1})
	var q *QuotaError
	if !errors.As(err, &q) || time.Until(q.ResetAt) > 2*time.Minute {
		t.Fatalf("erreur %v, attendu une reprise dans la minute", err)
	}
}

// A 401 (OpenSubtitles also answers it when it throttles) must make the film
// wait 24h, never finish it without subtitles.
func TestUnauthorizedWaitsInsteadOfSkipping(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
		}))
		c := &Client{HTTP: srv.Client(), APIKey: "k", base: srv.URL}
		_, err := c.Download(Subtitle{FileID: 1})
		srv.Close()
		var q *QuotaError
		if !errors.As(err, &q) || !q.Refused {
			t.Fatalf("%d: erreur %v, attendu un refus *QuotaError", status, err)
		}
		if d := time.Until(q.ResetAt); d < 23*time.Hour || d > 25*time.Hour {
			t.Fatalf("%d: reprise dans %v, attendu environ 24 h", status, d)
		}
	}
}

// OpenSubtitles may require the login token for the search too: the client
// logs in before searching (else 401 "missing token" made films wait forever).
func TestSearchLogsInFirst(t *testing.T) {
	logins := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			logins++
			w.Write([]byte(`{"token":"jeton"}`))
		case "/subtitles":
			if r.Header.Get("Authorization") != "Bearer jeton" {
				w.WriteHeader(http.StatusUnauthorized)
				w.Write([]byte(`{"message":"missing token"}`))
				return
			}
			w.Write([]byte(`{"data":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), APIKey: "k", Username: "moi", Password: "pw", base: srv.URL}
	for range 2 {
		if _, err := c.Search(Query{IMDbID: "tt0110907", Language: "fr"}); err != nil {
			t.Fatal(err)
		}
	}
	if logins != 1 {
		t.Fatalf("%d connexions, attendu 1", logins)
	}
}

// A refusal after a failed login says why: the password to fix.
func TestRefusalSaysWhyLoginFailed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"message":"missing token"}`))
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), APIKey: "k", Username: "moi", Password: "ancien", base: srv.URL}
	_, err := c.Search(Query{IMDbID: "tt0055031", Language: "fr"})
	var q *QuotaError
	if !errors.As(err, &q) || !q.Refused || !strings.Contains(q.Error(), "mot de passe incorrect") {
		t.Fatalf("erreur %v", err)
	}
}
