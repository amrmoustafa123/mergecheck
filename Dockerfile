FROM golang:1.22-alpine AS builder
WORKDIR /app
RUN apk add --no-cache git
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -o mergecheck ./cmd/mergecheck

FROM alpine:3.19
RUN apk add --no-cache ca-certificates git
WORKDIR /app
COPY --from=builder /app/mergecheck .
COPY web ./web
EXPOSE 8080
ENTRYPOINT ["./mergecheck"]