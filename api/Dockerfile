FROM node:24-alpine AS web

WORKDIR /build

COPY web/package.json web/package-lock.json ./
RUN npm ci

COPY web ./
RUN npm run build

FROM golang:1.27-alpine AS builder

WORKDIR /build

COPY go.mod go.sum ./
RUN go mod download

COPY api ./api
RUN CGO_ENABLED=0 go build -o main ./api

FROM alpine

RUN apk add --no-cache ca-certificates && adduser -S -D -H -h /app appuser

WORKDIR /app

COPY --from=builder /build/main ./
COPY --from=web /build/dist ./web/dist

USER appuser

EXPOSE 3000

CMD ["./main"]
