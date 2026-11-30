FROM golang:1.26.3-bookworm AS build

# Only UnDotum (regular + bold) is copied to the runtime image; the package ships ~20 other fonts.
RUN apt-get update \
	&& apt-get install -y --no-install-recommends fonts-unfonts-core \
	&& rm -rf /var/lib/apt/lists/*

WORKDIR /build

COPY go.mod go.sum ./
RUN go mod download

COPY . .
# Static binary: Alpine has musl, not glibc. The HTML template is embedded in the binary.
RUN CGO_ENABLED=0 go build -o /out/goexamgen ./src

# Alpine already ships the CA bundle needed for the HTTPS LLM endpoint.
FROM alpine:3

# pdftoppm renders pages without a text layer (scans, outlined slide text); Tesseract serves PAGE_FALLBACK=ocr.
RUN apk add --no-cache poppler-utils tesseract-ocr tesseract-ocr-data-eng

WORKDIR /app

COPY --from=build /usr/share/fonts/truetype/unfonts-core/UnDotum.ttf /usr/share/fonts/truetype/unfonts-core/UnDotumBold.ttf /usr/share/fonts/truetype/unfonts-core/
COPY --from=build /out/goexamgen /app/goexamgen

CMD ["/app/goexamgen"]
