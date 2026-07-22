FROM golang:1.25.5

WORKDIR /app
COPY . .

RUN go build -o /usr/local/bin/hyperfaas-compiler ./cmd/compiler/main.go

ENTRYPOINT ["hyperfaas-compiler"]