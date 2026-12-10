FROM golang:1.25-alpine AS builder

ENV GOWORK=off
WORKDIR /app/services/DataProcessorService

# Local modules are referenced with replace directives.
COPY authkit/ /app/authkit/
COPY dbkit/ /app/dbkit/
COPY pkg/ /app/pkg/
COPY services/SearchService/ /app/services/SearchService/
COPY services/DataProcessorService/go.mod services/DataProcessorService/go.sum ./
RUN go mod download

COPY services/DataProcessorService/ ./
RUN CGO_ENABLED=0 go build -o /data_processor_service-app ./cmd

FROM alpine:3.22

RUN apk --no-cache add ca-certificates tzdata && adduser -D -u 10001 app
WORKDIR /app
COPY --from=builder /data_processor_service-app .
USER app
CMD ["./data_processor_service-app"]
