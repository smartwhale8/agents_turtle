# syntax=docker/dockerfile:1.7

# Build stage. The builder image is thrown away after the binary is compiled.
FROM golang:1.22-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY server ./server
COPY client ./client
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/server ./server

# Runtime stage. Distroless nonroot base: no shell, no package manager, runs
# as UID 65532. Matches the hardened chart's container security defaults.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/server /server
USER nonroot:nonroot
EXPOSE 8443
ENTRYPOINT ["/server"]
