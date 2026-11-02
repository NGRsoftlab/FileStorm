FROM golang:1.26-alpine AS builder

# Рабочая директория
WORKDIR /app

# Копируем файлы зависимостей
COPY go.mod go.sum ./
RUN go mod download

# Копируем код
COPY . .

# Собираем приложение
ARG APP_VERSION=dev
ARG APP_COMMIT=unknown
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags "-X file-generator/internal/buildinfo.Version=${APP_VERSION} -X file-generator/internal/buildinfo.Commit=${APP_COMMIT} -X file-generator/internal/buildinfo.BuiltAt=$(date -u +%Y-%m-%dT%H:%M:%SZ)" -o file-generator ./cmd/generator

# Финальный образ (остальная часть без изменений)
FROM alpine:latest
WORKDIR /root/
COPY --from=builder /app/file-generator .
COPY --from=builder /app/configs/ ./configs/
COPY --from=builder /app/docs/ ./docs/
COPY --from=builder /app/web/ ./web/
RUN mkdir -p /app/multicheck/storage/input
EXPOSE 8080
CMD ["./file-generator"]
