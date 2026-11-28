FROM golang:1.25-alpine AS builder

ENV GOWORK=off
WORKDIR /app/services/PaymentService

# Local modules are referenced with replace directives.
COPY authkit/ /app/authkit/
COPY dbkit/ /app/dbkit/
COPY services/PaymentService/go.mod services/PaymentService/go.sum ./
RUN go mod download

COPY services/PaymentService/ ./
RUN CGO_ENABLED=0 go build -o /payment_service-app ./cmd

FROM alpine:latest

RUN apk --no-cache add ca-certificates tzdata
WORKDIR /root/
COPY --from=builder /payment_service-app .
CMD ["./payment_service-app"]
