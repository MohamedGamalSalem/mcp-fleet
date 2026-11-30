FROM golang:1.25 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/fleet-relay ./cmd/fleet-relay

FROM alpine:3.22
RUN apk add --no-cache ca-certificates \
    && mkdir -p /data \
    && chown nobody:nobody /data
COPY --from=build /out/fleet-relay /usr/local/bin/fleet-relay
EXPOSE 8787
VOLUME /data
USER nobody
ENTRYPOINT ["fleet-relay"]
CMD ["serve", "--listen", ":8787", "--db", "/data/fleet.db"]
