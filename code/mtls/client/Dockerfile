# syntax=docker/dockerfile:1.7

FROM golang:1.22-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY server ./server
COPY client ./client
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/client ./client

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/client /client
USER nonroot:nonroot
ENTRYPOINT ["/client"]
