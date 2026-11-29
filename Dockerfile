FROM alpine:3.19
RUN apk add --no-cache ca-certificates 2>/dev/null || true
COPY mergecheck /mergecheck/mergecheck
COPY web /mergecheck/web
WORKDIR /mergecheck
ENTRYPOINT ["/mergecheck/mergecheck"]
