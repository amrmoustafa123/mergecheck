FROM golang:1.27.1-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/mergecheck ./cmd/mergecheck \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/mc-eval ./cmd/mc-eval

FROM alpine:3.20
# git + docker-cli are only used by the Docker sandbox backend; the Kubernetes backend needs neither
RUN apk add --no-cache git docker-cli ca-certificates && adduser -D -u 10001 mergecheck
ARG GIT_COMMIT=unknown
ARG BUILD_TIME=unknown
ENV GIT_COMMIT=${GIT_COMMIT} \
    BUILD_TIME=${BUILD_TIME}
COPY --from=build /out/mergecheck /out/mc-eval /usr/local/bin/
COPY eval /eval
ENV DATA_DIR=/data
EXPOSE 8080
USER 10001
ENTRYPOINT ["mergecheck"]
