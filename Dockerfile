FROM golang:1.26.3-bookworm AS build

# Only UnDotum (regular + bold) is copied to the runtime image; the package ships ~20 other fonts.
RUN apt-get update \
	&& apt-get install -y --no-install-recommends fonts-unfonts-core \
	&& rm -rf /var/lib/apt/lists/*

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
# Static binary: Alpine has musl, not glibc.
RUN CGO_ENABLED=0 go build -o /out/goexamgen .

# Alpine already ships the CA bundle needed for the HTTPS LLM endpoint.
FROM alpine:3

WORKDIR /app

COPY --from=build /usr/share/fonts/truetype/unfonts-core/UnDotum.ttf /usr/share/fonts/truetype/unfonts-core/UnDotumBold.ttf /usr/share/fonts/truetype/unfonts-core/
COPY --from=build /out/goexamgen /app/goexamgen
COPY templates /app/templates

CMD ["/app/goexamgen"]
