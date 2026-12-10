FROM golang:1.25-alpine AS builder

# The service does not depend on the other modules of the workspace, so it is built on its own.
ENV GOWORK=off
WORKDIR /app/services/UserService

COPY authkit/ /app/authkit/
COPY dbkit/ /app/dbkit/
COPY services/UserService/go.mod services/UserService/go.sum ./
RUN go mod download

COPY services/UserService/ ./
RUN CGO_ENABLED=0 go build -o /user_service-app ./cmd

FROM alpine:3.22

RUN apk --no-cache add ca-certificates tzdata && adduser -D -u 10001 app
WORKDIR /app
COPY --from=builder /user_service-app .
USER app
CMD ["./user_service-app"]
