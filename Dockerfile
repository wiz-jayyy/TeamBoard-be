# ---- Build stage: compile a static Go binary ----
FROM golang:1.27-alpine AS build
WORKDIR /src
# Download modules first: this layer is cached until go.mod/go.sum change.
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# The API runs the job worker inside itself (EMBEDDED_WORKER=true), so one
# binary is enough. Build ./cmd/worker too if you want to scale workers apart.
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/api ./cmd/api

# ---- Run stage: tiny image with only the binary (no shell, non-root) ----
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/api /api
ENV APP_ENV=production
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/api"]
