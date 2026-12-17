.PHONY: generate test frontend-build build up down dev dev-down dev-logs

DEV_COMPOSE = docker compose -p blog-dev -f compose.yaml -f compose.dev.yaml

generate:
	cd backend && go generate ./...

test:
	cd backend && go test ./...

frontend-build:
	cd frontend && npm ci && npm run build

build:
	docker compose build

up:
	docker compose up -d --build

down:
	docker compose down

dev:
	$(DEV_COMPOSE) up -d --build

dev-down:
	$(DEV_COMPOSE) down

dev-logs:
	$(DEV_COMPOSE) logs -f
