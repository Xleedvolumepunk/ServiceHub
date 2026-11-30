# ServiceHub

A small Go REST backend for plan, order, simulated-payment and subscription management. This is a portfolio MVP.

## Requirements
- Go 1.23+
- Docker / Docker Compose

## Run
1. Start PostgreSQL: `docker compose up -d`
2. Start the API: `go run ./cmd/api`
3. API is at `http://localhost:8080`

Database connection can be overridden with `DATABASE_URL` (defaults to the local Compose database).

## Endpoints
- `GET /health`
- `GET /plans`
- `POST /users` — `{ "email": "user@example.com" }`
- `POST /orders` — `{ "user_id": 1, "plan_id": 1 }`
- `POST /orders/{id}/pay` — simulated payment; atomically records payment, marks order paid, and creates a subscription
- `GET /subscriptions?user_id=1`
- `POST /subscriptions/{id}/cancel`
- `POST /admin/plans` — `{ "name": "Premium", "price_cents": 150000, "duration_days": 30 }`

## Example flow
```bash
curl http://localhost:8080/plans
curl -X POST http://localhost:8080/users -H 'Content-Type: application/json' -d '{"email":"demo@example.com"}'
curl -X POST http://localhost:8080/orders -H 'Content-Type: application/json' -d '{"user_id":1,"plan_id":1}'
curl -X POST http://localhost:8080/orders/1/pay
curl 'http://localhost:8080/subscriptions?user_id=1'
```

Payment is mocked, no real money or payment-provider integration. This is an MVP and not production-ready: authentication, authorization, idempotency, external payment integration, migration tooling, and fuller tests are future work.
