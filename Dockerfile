FROM golang:1.25-alpine AS builder

# Устанавливаем зависимости, включая swag
RUN apk add --no-cache git && \
    go install github.com/swaggo/swag/cmd/swag@latest

# Рабочая директория
WORKDIR /app

# Копируем файлы зависимостей
COPY go.mod go.sum ./
RUN go mod download

# Копируем код
COPY . .

# Генерируем Swagger‑документацию
RUN swag init -g cmd/generator/main.go -o docs --parseDependency --parseInternal

# Собираем приложение
RUN CGO_ENABLED=0 GOOS=linux go build -a -installsuffix cgo -o file-generator cmd/generator/main.go

# Финальный образ (остальная часть без изменений)
FROM alpine:latest
RUN apk --no-cache add curl wget
WORKDIR /root/
COPY --from=builder /app/file-generator .
COPY --from=builder /app/configs/ ./configs/
COPY --from=builder /app/docs/ ./docs/
RUN mkdir -p generated_files
EXPOSE 8080
CMD ["./file-generator"]
