FROM golang:1.25 AS build
WORKDIR /src
COPY go.mod go.sum ./
# Optional build-only CA bundle for networks with a private package proxy.
RUN --mount=type=secret,id=go_ca,target=/etc/ssl/certs/ca-certificates.crt go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/fleet-relay ./cmd/fleet-relay

FROM alpine:3.22
# Alpine ships ca-certificates-bundle, which Go uses directly.
RUN test -s /etc/ssl/certs/ca-certificates.crt \
    && mkdir -p /data \
    && chown nobody:nobody /data
COPY --from=build /out/fleet-relay /usr/local/bin/fleet-relay
EXPOSE 8787
VOLUME /data
USER nobody
ENTRYPOINT ["fleet-relay"]
CMD ["serve", "--listen", ":8787", "--db", "/data/fleet.db"]
