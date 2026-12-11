FROM golang:alpine AS builder

WORKDIR /build

COPY go.mod go.sum ./
RUN go mod download

COPY api ./api
RUN CGO_ENABLED=0 go build -o main ./api

# stage 2
FROM alpine

RUN adduser -S -D -H -h /app appuser

WORKDIR /app

COPY --from=builder /build/main ./

USER appuser

EXPOSE 3000

CMD ["./main"]
