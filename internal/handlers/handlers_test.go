package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestDecode(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantErr bool
	}{
		{
			name:    "valid JSON",
			body:    `{"email":"test@example.com"}`,
			wantErr: false,
		},
		{
			name:    "invalid JSON",
			body:    `{"email":`,
			wantErr: true,
		},
		{
			name:    "unknown field",
			body:    `{"email":"test@example.com","age":20}`,
			wantErr: true,
		},
		{
			name:    "multiple JSON objects",
			body:    `{"email":"test@example.com"}{"email":"second@example.com"}`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(
				http.MethodPost,
				"/",
				strings.NewReader(tt.body),
			)

			var data struct {
				Email string `json:"email"`
			}

			err := decode(req, &data)

			if (err != nil) != tt.wantErr {
				t.Fatalf("decode() error = %v, wantErr = %v", err, tt.wantErr)
			}
		})
	}
}

func TestIDParam(t *testing.T) {
	tests := []struct {
		name    string
		id      string
		want    int64
		wantErr bool
	}{
		{name: "valid ID", id: "42", want: 42},
		{name: "zero ID", id: "0", wantErr: true},
		{name: "negative ID", id: "-5", wantErr: true},
		{name: "invalid ID", id: "abc", wantErr: true},
		{name: "empty ID", id: "", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)

			routeCtx := chi.NewRouteContext()
			routeCtx.URLParams.Add("id", tt.id)

			req = req.WithContext(
				context.WithValue(req.Context(), chi.RouteCtxKey, routeCtx),
			)

			got, err := idParam(req)

			if (err != nil) != tt.wantErr {
				t.Fatalf("idParam() error = %v, wantErr = %v", err, tt.wantErr)
			}

			if err == nil && got != tt.want {
				t.Fatalf("idParam() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestHealth(t *testing.T) {
	h := &Handler{}

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()

	h.Health(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status code = %d, want %d", rec.Code, http.StatusOK)
	}

	if contentType := rec.Header().Get("Content-Type"); contentType != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", contentType)
	}

	var response struct {
		Status string `json:"status"`
	}

	if err := json.NewDecoder(rec.Body).Decode(&response); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if response.Status != "ok" {
		t.Fatalf("status = %q, want %q", response.Status, "ok")
	}
}
