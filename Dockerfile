FROM golang:1.26.3-bookworm AS build

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN go build -o /out/goexamgen .

FROM debian:bookworm-slim

WORKDIR /app

COPY --from=build /out/goexamgen /app/goexamgen
COPY templates /app/templates

CMD ["/app/goexamgen"]
