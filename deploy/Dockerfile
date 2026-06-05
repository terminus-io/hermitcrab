# Stage 1: Build
FROM docker.m.daocloud.io/library/golang:1.25-alpine AS builder
WORKDIR /app
ENV GOPROXY=http://goproxy.cn,direct
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -ldflags="-s -w" \
    -o /hermitcrab \
    ./cmd/hermitcrab/

# Stage 2: Runtime
FROM gcr.m.daocloud.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=builder /hermitcrab /app/hermitcrab

USER nonroot:nonroot
EXPOSE 8080
EXPOSE 8081
EXPOSE 8082

ENTRYPOINT ["/app/hermitcrab"]
