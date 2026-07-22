ARG GO_VERSION=1.25.5

FROM golang:${GO_VERSION} AS builder

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG COMPONENT=worker
RUN echo "Building component: ${COMPONENT}"

RUN case "${COMPONENT}" in \
    "worker") \
        go build -o app ./cmd/worker/main.go ;; \
    "leaf") \
        go build -o app ./cmd/leaf/main.go ;; \
    "imagestore") \
        go build -o app ./cmd/imagestore/main.go ;; \
    "routingcontroller") \
        go build -o app ./cmd/routing-controller/main.go ;; \
    *) \
        echo "Unknown component: ${COMPONENT}" && exit 1 ;; \
    esac

FROM golang:${GO_VERSION}

# Install runtime dependencies based on component
ARG COMPONENT=worker
RUN case "${COMPONENT}" in \
    "worker"|"leaf"|"imagestore"|"routingcontroller") \
        apt-get update && apt-get install -y netcat-openbsd bash ;; \
    esac

WORKDIR /app

# Copy the built binary
COPY --from=builder /app/app ./app
RUN chmod +x ./app

# Set default command (can be overridden in compose)
CMD ["./app"]