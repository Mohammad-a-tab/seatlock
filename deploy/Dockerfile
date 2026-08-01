# syntax=docker/dockerfile:1

FROM golang:1.22-alpine AS build
WORKDIR /src

COPY go.mod go.sum* ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /out/seatlock ./cmd/api

FROM alpine:3.20
RUN adduser -D -u 10001 seatlock
COPY --from=build /out/seatlock /usr/local/bin/seatlock
USER seatlock
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/seatlock"]
