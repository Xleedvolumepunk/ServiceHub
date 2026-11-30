package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Handler struct {
	db *pgxpool.Pool
}

func New(pool *pgxpool.Pool) *Handler {
	return &Handler{db: pool}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decode(r *http.Request, v any) error {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(v); err != nil {
		return err
	}

	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("request must contain a single JSON object")
	}

	return nil
}

func idParam(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("invalid id")
	}
	return id, nil
}

// Health checks whether the API is running.
func (h *Handler) Health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status": "ok",
	})
}

// ListPlans returns all active plans.
func (h *Handler) ListPlans(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.Query(
		r.Context(),
		"SELECT id, name, price_cents, duration_days, active FROM plans WHERE active=true ORDER BY id",
	)
	if err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}
	defer rows.Close()

	type plan struct {
		ID       int64  `json:"id"`
		Name     string `json:"name"`
		Price    int64  `json:"price_cents"`
		Duration int    `json:"duration_days"`
		Active   bool   `json:"active"`
	}

	result := []plan{}

	for rows.Next() {
		var p plan

		if err := rows.Scan(
			&p.ID,
			&p.Name,
			&p.Price,
			&p.Duration,
			&p.Active,
		); err != nil {
			fail(w, http.StatusInternalServerError, "database error")
			return
		}

		result = append(result, p)
	}

	if err := rows.Err(); err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}

	writeJSON(w, http.StatusOK, result)
}

// CreateUser creates a new user.
func (h *Handler) CreateUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email string `json:"email"`
	}

	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	req.Email = strings.TrimSpace(req.Email)

	if req.Email == "" || !strings.Contains(req.Email, "@") {
		fail(w, http.StatusBadRequest, "valid email is required")
		return
	}

	var id int64

	err := h.db.QueryRow(
		r.Context(),
		"INSERT INTO users(email) VALUES($1) RETURNING id",
		req.Email,
	).Scan(&id)

	if err != nil {
		fail(w, http.StatusConflict, "email already exists or invalid")
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"id":    id,
		"email": req.Email,
	})
}

// CreateOrder creates a pending order for an active plan.
func (h *Handler) CreateOrder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UserID int64 `json:"user_id"`
		PlanID int64 `json:"plan_id"`
	}

	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	if req.UserID <= 0 || req.PlanID <= 0 {
		fail(w, http.StatusBadRequest, "user_id and plan_id must be positive")
		return
	}

	var id int64

	err := h.db.QueryRow(
		r.Context(),
		`INSERT INTO orders(user_id, plan_id)
		SELECT $1, $2
		WHERE EXISTS (
			SELECT 1 FROM plans WHERE id=$2 AND active=true
		)
		RETURNING id`,
		req.UserID,
		req.PlanID,
	).Scan(&id)

	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, http.StatusNotFound, "active plan not found")
		return
	}

	if err != nil {
		fail(w, http.StatusNotFound, "user or plan not found")
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"order_id": id,
		"status":   "pending",
	})
}

// PayOrder simulates successful payment and activates the subscription atomically.
func (h *Handler) PayOrder(w http.ResponseWriter, r *http.Request) {
	orderID, err := idParam(r)
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid order id")
		return
	}

	tx, err := h.db.Begin(r.Context())
	if err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}
	defer tx.Rollback(r.Context())

	var userID, planID, price int64
	var days int

	err = tx.QueryRow(
		r.Context(),
		`SELECT o.user_id, o.plan_id, p.price_cents, p.duration_days
		FROM orders o
		JOIN plans p ON p.id=o.plan_id
		WHERE o.id=$1 AND o.status='pending'
		FOR UPDATE`,
		orderID,
	).Scan(&userID, &planID, &price, &days)

	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, http.StatusNotFound, "pending order not found")
		return
	}

	if err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}

	_, err = tx.Exec(
		r.Context(),
		"INSERT INTO payments(order_id, status, amount_cents) VALUES($1, 'succeeded', $2)",
		orderID,
		price,
	)
	if err != nil {
		fail(w, http.StatusInternalServerError, "payment record failed")
		return
	}

	_, err = tx.Exec(
		r.Context(),
		"UPDATE orders SET status='paid' WHERE id=$1",
		orderID,
	)
	if err != nil {
		fail(w, http.StatusInternalServerError, "order update failed")
		return
	}

	var subID int64

	err = tx.QueryRow(
		r.Context(),
		`INSERT INTO subscriptions(user_id, plan_id, order_id, expires_at)
		VALUES($1, $2, $3, NOW()+($4 * INTERVAL '1 day'))
		RETURNING id`,
		userID,
		planID,
		orderID,
		days,
	).Scan(&subID)

	if err != nil {
		fail(w, http.StatusInternalServerError, "subscription creation failed")
		return
	}

	if err := tx.Commit(r.Context()); err != nil {
		fail(w, http.StatusInternalServerError, "transaction failed")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"order_id":        orderID,
		"payment":         "succeeded",
		"subscription_id": subID,
		"status":          "active",
	})
}

// ListSubscriptions returns subscriptions for a user.
func (h *Handler) ListSubscriptions(w http.ResponseWriter, r *http.Request) {
	userID, err := strconv.ParseInt(
		r.URL.Query().Get("user_id"),
		10,
		64,
	)

	if err != nil || userID <= 0 {
		fail(w, http.StatusBadRequest, "valid user_id query is required")
		return
	}

	rows, err := h.db.Query(
		r.Context(),
		`SELECT s.id, s.plan_id, s.status, s.started_at, s.expires_at
		FROM subscriptions s
		WHERE s.user_id=$1
		ORDER BY s.id`,
		userID,
	)
	if err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}
	defer rows.Close()

	type sub struct {
		ID      int64     `json:"id"`
		PlanID  int64     `json:"plan_id"`
		Status  string    `json:"status"`
		Started time.Time `json:"started_at"`
		Expires time.Time `json:"expires_at"`
	}

	result := []sub{}

	for rows.Next() {
		var s sub

		if err := rows.Scan(
			&s.ID,
			&s.PlanID,
			&s.Status,
			&s.Started,
			&s.Expires,
		); err != nil {
			fail(w, http.StatusInternalServerError, "database error")
			return
		}

		result = append(result, s)
	}

	if err := rows.Err(); err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}

	writeJSON(w, http.StatusOK, result)
}

// CancelSubscription cancels an active subscription.
func (h *Handler) CancelSubscription(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r)
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid subscription id")
		return
	}

	tag, err := h.db.Exec(
		r.Context(),
		`UPDATE subscriptions
		SET status='cancelled', cancelled_at=NOW()
		WHERE id=$1 AND status='active'`,
		id,
	)

	if err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}

	if tag.RowsAffected() == 0 {
		fail(w, http.StatusNotFound, "active subscription not found")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"subscription_id": id,
		"status":          "cancelled",
	})
}

// CreatePlan creates a new subscription plan.
func (h *Handler) CreatePlan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name  string `json:"name"`
		Price int64  `json:"price_cents"`
		Days  int    `json:"duration_days"`
	}

	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	req.Name = strings.TrimSpace(req.Name)

	if req.Name == "" || req.Price < 0 || req.Days <= 0 {
		fail(
			w,
			http.StatusBadRequest,
			"name, non-negative price_cents and positive duration_days are required",
		)
		return
	}

	var id int64

	err := h.db.QueryRow(
		r.Context(),
		"INSERT INTO plans(name, price_cents, duration_days) VALUES($1, $2, $3) RETURNING id",
		req.Name,
		req.Price,
		req.Days,
	).Scan(&id)

	if err != nil {
		fail(w, http.StatusInternalServerError, "database error")
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"id":            id,
		"name":          req.Name,
		"price_cents":   req.Price,
		"duration_days": req.Days,
	})
}
