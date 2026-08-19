FROM golang:1.25-alpine AS build
WORKDIR /src

# Dependencies first, so a source-only change does not re-download the module
# cache.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
# Static build: the distroless base has no libc to link against.
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/sbx ./cmd/api

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/sbx /sbx
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/sbx"]
