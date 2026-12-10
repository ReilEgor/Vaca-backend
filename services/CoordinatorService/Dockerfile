FROM golang:1.25-alpine AS builder

WORKDIR /app

COPY services/CoordinatorService/go.mod ./services/CoordinatorService/

COPY pkg/go.mod pkg/go.sum ./pkg/

WORKDIR /app/services/CoordinatorService
RUN go mod download

WORKDIR /app
COPY . .

RUN go build -o /coordinator_service-app ./services/CoordinatorService/cmd

FROM alpine:3.22

RUN apk --no-cache add ca-certificates tzdata && adduser -D -u 10001 app
WORKDIR /app
COPY --from=builder /coordinator_service-app .
USER app
CMD ["./coordinator_service-app"]