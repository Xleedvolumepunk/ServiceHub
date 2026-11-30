package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"servicehub/internal/db"
)

func setupIntegrationTest(t *testing.T) (*pgxpool.Pool, http.Handler) {
	t.Helper()

	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Fatal("TEST_DATABASE_URL is not set")
	}

	parsedURL, err := url.Parse(databaseURL)
	if err != nil {
		t.Fatalf("invalid TEST_DATABASE_URL: %v", err)
	}

	if strings.TrimPrefix(parsedURL.Path, "/") != "servicehub_test" {
		t.Fatal("integration tests may only use servicehub_test database")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatalf("connect to test database: %v", err)
	}

	t.Cleanup(pool.Close)

	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("ping test database: %v", err)
	}

	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("run migrations: %v", err)
	}

	_, err = pool.Exec(ctx, `
		TRUNCATE TABLE
			payments,
			subscriptions,
			orders,
			users
		RESTART IDENTITY CASCADE
	`)
	if err != nil {
		t.Fatalf("clean test database: %v", err)
	}

	h := New(pool)

	r := chi.NewRouter()
	r.Get("/health", h.Health)
	r.Get("/plans", h.ListPlans)
	r.Post("/users", h.CreateUser)
	r.Post("/orders", h.CreateOrder)
	r.Post("/orders/{id}/pay", h.PayOrder)
	r.Get("/subscriptions", h.ListSubscriptions)
	r.Post("/subscriptions/{id}/cancel", h.CancelSubscription)
	r.Post("/admin/plans", h.CreatePlan)

	return pool, r
}

func integrationRequest(
	t *testing.T,
	handler http.Handler,
	method string,
	path string,
	body string,
) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(
		method,
		path,
		bytes.NewBufferString(body),
	)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	return rec
}

func TestOrderLifecycle(t *testing.T) {
	_, router := setupIntegrationTest(t)

	// 1. Create user.
	userResponse := integrationRequest(
		t,
		router,
		http.MethodPost,
		"/users",
		`{"email":"integration@example.com"}`,
	)

	if userResponse.Code != http.StatusCreated {
		t.Fatalf("create user: status = %d, body = %s",
			userResponse.Code, userResponse.Body.String())
	}

	var user struct {
		ID int64 `json:"id"`
	}

	if err := json.Unmarshal(userResponse.Body.Bytes(), &user); err != nil {
		t.Fatalf("decode user response: %v", err)
	}

	if user.ID <= 0 {
		t.Fatal("created user has invalid ID")
	}

	// 2. Get available plans.
	plansResponse := integrationRequest(
		t,
		router,
		http.MethodGet,
		"/plans",
		"",
	)

	if plansResponse.Code != http.StatusOK {
		t.Fatalf("list plans: status = %d", plansResponse.Code)
	}

	var plans []struct {
		ID int64 `json:"id"`
	}

	if err := json.Unmarshal(plansResponse.Body.Bytes(), &plans); err != nil {
		t.Fatalf("decode plans: %v", err)
	}

	if len(plans) == 0 {
		t.Fatal("no active plans found")
	}

	// 3. Create order.
	orderBody := `{"user_id":` +
		strconv.FormatInt(user.ID, 10) +
		`,"plan_id":` +
		strconv.FormatInt(plans[0].ID, 10) +
		`}`

	orderResponse := integrationRequest(
		t,
		router,
		http.MethodPost,
		"/orders",
		orderBody,
	)

	if orderResponse.Code != http.StatusCreated {
		t.Fatalf("create order: status = %d, body = %s",
			orderResponse.Code, orderResponse.Body.String())
	}

	var order struct {
		OrderID int64  `json:"order_id"`
		Status  string `json:"status"`
	}

	if err := json.Unmarshal(orderResponse.Body.Bytes(), &order); err != nil {
		t.Fatalf("decode order: %v", err)
	}

	if order.OrderID <= 0 || order.Status != "pending" {
		t.Fatalf("unexpected order: %+v", order)
	}

	// 4. Pay order.
	payPath := "/orders/" + strconv.FormatInt(order.OrderID, 10) + "/pay"

	payResponse := integrationRequest(
		t,
		router,
		http.MethodPost,
		payPath,
		"",
	)

	if payResponse.Code != http.StatusOK {
		t.Fatalf("pay order: status = %d, body = %s",
			payResponse.Code, payResponse.Body.String())
	}

	var payment struct {
		SubscriptionID int64  `json:"subscription_id"`
		Status         string `json:"status"`
		Payment        string `json:"payment"`
	}

	if err := json.Unmarshal(payResponse.Body.Bytes(), &payment); err != nil {
		t.Fatalf("decode payment: %v", err)
	}

	if payment.SubscriptionID <= 0 ||
		payment.Status != "active" ||
		payment.Payment != "succeeded" {
		t.Fatalf("unexpected payment response: %+v", payment)
	}

	// 5. Repeated payment must fail.
	repeatPayResponse := integrationRequest(
		t,
		router,
		http.MethodPost,
		payPath,
		"",
	)

	if repeatPayResponse.Code != http.StatusNotFound {
		t.Fatalf("repeated payment: status = %d, want 404",
			repeatPayResponse.Code)
	}

	// 6. Check subscription.
	subscriptionsResponse := integrationRequest(
		t,
		router,
		http.MethodGet,
		"/subscriptions?user_id="+strconv.FormatInt(user.ID, 10),
		"",
	)

	if subscriptionsResponse.Code != http.StatusOK {
		t.Fatalf("list subscriptions: status = %d",
			subscriptionsResponse.Code)
	}

	var subscriptions []struct {
		ID     int64  `json:"id"`
		Status string `json:"status"`
	}

	if err := json.Unmarshal(
		subscriptionsResponse.Body.Bytes(),
		&subscriptions,
	); err != nil {
		t.Fatalf("decode subscriptions: %v", err)
	}

	if len(subscriptions) != 1 {
		t.Fatalf("subscriptions count = %d, want 1", len(subscriptions))
	}

	if subscriptions[0].Status != "active" {
		t.Fatalf("subscription status = %s, want active",
			subscriptions[0].Status)
	}

	// 7. Cancel subscription.
	cancelPath := "/subscriptions/" +
		strconv.FormatInt(payment.SubscriptionID, 10) +
		"/cancel"

	cancelResponse := integrationRequest(
		t,
		router,
		http.MethodPost,
		cancelPath,
		"",
	)

	if cancelResponse.Code != http.StatusOK {
		t.Fatalf("cancel subscription: status = %d, body = %s",
			cancelResponse.Code, cancelResponse.Body.String())
	}

	// 8. Repeated cancellation must fail.
	repeatCancelResponse := integrationRequest(
		t,
		router,
		http.MethodPost,
		cancelPath,
		"",
	)

	if repeatCancelResponse.Code != http.StatusNotFound {
		t.Fatalf("repeated cancellation: status = %d, want 404",
			repeatCancelResponse.Code)
	}
}
