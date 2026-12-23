FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY cmd ./cmd
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/pay265 ./cmd/api

FROM alpine:3.20
RUN adduser -D -H -u 10001 app
COPY --from=build /out/pay265 /usr/local/bin/pay265
USER app
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/pay265"]
