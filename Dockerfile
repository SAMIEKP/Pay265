FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY cmd ./cmd
COPY internal ./internal
COPY admin ./admin
COPY ussd ./ussd
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/pay265 ./cmd/api
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/pay265-seed ./cmd/seed
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/pay265-settlement ./cmd/settlement
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/pay265-reconcile ./cmd/reconcile

FROM alpine:3.20
RUN adduser -D -H -u 10001 app
COPY --from=build /out/pay265 /usr/local/bin/pay265
COPY --from=build /out/pay265-seed /usr/local/bin/pay265-seed
COPY --from=build /out/pay265-settlement /usr/local/bin/pay265-settlement
COPY --from=build /out/pay265-reconcile /usr/local/bin/pay265-reconcile
USER app
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/pay265"]
