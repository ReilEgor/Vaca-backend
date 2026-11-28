FROM golang:1.25-alpine AS builder

ENV GOWORK=off
WORKDIR /app/services/NotificationService

# Local modules are referenced with replace directives.
COPY authkit/ /app/authkit/
COPY dbkit/ /app/dbkit/
COPY pkg/ /app/pkg/
COPY services/NotificationService/go.mod services/NotificationService/go.sum ./
RUN go mod download

COPY services/NotificationService/ ./
RUN CGO_ENABLED=0 go build -o /notification_service-app ./cmd

FROM alpine:latest

RUN apk --no-cache add ca-certificates tzdata
WORKDIR /root/
COPY --from=builder /notification_service-app .
CMD ["./notification_service-app"]
