package main

import (
 "context"
 "log"
 "net/http"
 "os"
 "time"

 "github.com/go-chi/chi/v5"
 "github.com/go-chi/chi/v5/middleware"
 "servicehub/internal/db"
 "servicehub/internal/handlers"
)

func main() {
 ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
 defer cancel()
 pool, err := db.Connect(ctx, os.Getenv("DATABASE_URL"))
 if err != nil { log.Fatal(err) }
 defer pool.Close()
 if err := db.Migrate(ctx, pool); err != nil { log.Fatal(err) }

 h := handlers.New(pool)
 r := chi.NewRouter()
 r.Use(middleware.Logger)
 r.Use(middleware.Recoverer)
 r.Get("/health", h.Health)
 r.Get("/plans", h.ListPlans)
 r.Post("/users", h.CreateUser)
 r.Post("/orders", h.CreateOrder)
 r.Post("/orders/{id}/pay", h.PayOrder)
 r.Get("/subscriptions", h.ListSubscriptions)
 r.Post("/subscriptions/{id}/cancel", h.CancelSubscription)
 r.Post("/admin/plans", h.CreatePlan)

 addr := ":8080"
 log.Printf("ServiceHub listening on %s", addr)
 log.Fatal(http.ListenAndServe(addr, r))
}
