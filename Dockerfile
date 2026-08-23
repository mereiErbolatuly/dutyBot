FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /dutybot .

FROM alpine:3.23
RUN apk add --no-cache ca-certificates tzdata && adduser -D -H -u 10001 dutybot
USER dutybot
WORKDIR /app
COPY --from=build /dutybot /usr/local/bin/dutybot
EXPOSE 8080
ENTRYPOINT ["dutybot"]
