.PHONY: run build test lint fmt tidy air \
        up down nuke logs ps \
        migrate-up migrate-down migrate-status \
        dev psql pgb

run:
	go run ./cmd/api

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/api ./cmd/api

test:
	go test -race -cover ./...

lint:
	golangci-lint run

fmt:
	go fmt ./...

tidy:
	go mod tidy

air:
	air -c .air.toml

up:
	docker compose up -d

down:
	docker compose down

nuke:
	docker compose down -v

logs:
	docker compose logs -f

ps:
	docker compose ps

MIGRATE_DSN ?= postgres://mrstore:MrStoreLocalDev2026@localhost:5433/mrstore_dev?sslmode=disable

migrate-up:
	migrate -path ./migrations -database "$(MIGRATE_DSN)" up

migrate-down:
	migrate -path ./migrations -database "$(MIGRATE_DSN)" down 1

migrate-status:
	migrate -path ./migrations -database "$(MIGRATE_DSN)" version

dev: up migrate-up
	go run ./cmd/api

psql:
	docker exec -it mr-store-postgres psql -U mrstore -d mrstore_dev

pgb:
	PGPASSWORD=MrStoreLocalDev2026 psql -h localhost -p 6432 -U mrstore -d mrstore_dev
obs-up:
	docker compose -f docker-compose.yml -f docker-compose.obs.yml up -d

obs-down:
	docker compose -f docker-compose.yml -f docker-compose.obs.yml down	
run-obs:
	mkdir -p logs
	LOG_FORMAT=json go run ./cmd/api 2>&1 | tee -a logs/api.log	