# For more information, see https://github.com/casey/just

set dotenv-load
set export
set windows-shell := ["powershell"]
set shell := ["bash", "-c"]

default:
  @just --list --unsorted

############################
# Building Stuff
############################

# generate the proto files
proto:
    @echo "Generating proto files"
    protoc --proto_path=proto "proto/function/function.proto" --go_out=proto --go_opt=paths=source_relative --go-grpc_out=proto --go-grpc_opt=paths=source_relative
    protoc --proto_path=proto "proto/worker/worker.proto" --go_out=proto --go_opt=paths=source_relative --go-grpc_out=proto --go-grpc_opt=paths=source_relative
    protoc --proto_path=proto "proto/leaf/leaf.proto" --go_out=proto --go_opt=paths=source_relative --go-grpc_out=proto --go-grpc_opt=paths=source_relative
    protoc --proto_path=proto "proto/common/common.proto" --go_out=proto --go_opt=paths=source_relative --go-grpc_out=proto --go-grpc_opt=paths=source_relative
    protoc --proto_path=proto "proto/routingcontroller/routingcontroller.proto" --go_out=proto --go_opt=paths=source_relative --go-grpc_out=proto --go-grpc_opt=paths=source_relative

gen-function-protos:
    #!/bin/bash
    echo "Generating proto files for functions"
    find ./functions/go/*/pb -name "*.proto" -type f | while read proto_file; do
        echo "Generating from $proto_file";
        protoc --go_out=. --go_opt=paths=source_relative --go-grpc_out=. --go-grpc_opt=paths=source_relative "$proto_file";
    done

build-compiler:
    docker build -t hyperfaas-compiler -f cmd/compiler/Dockerfile .

############################
# Build Commands
############################

# Builds Docker, Go Plugins, JIT, AoT, and Interpreted functions for Go functions
# Build IT, AoT, and Interpreted functions for Rust functions
build-all:
    @echo "Building all artifacts for Go functions..."
    find ./functions/languages/go/*/ -maxdepth 0 -type d 2>/dev/null | xargs -I {} bash -c '\
        func=$(basename "{}"); \
        echo "==> Go: $func"; \
        just build-plugin "$func" && \
        just build-jit-go "$func" && \
        just build-aot "$func" && \
        just build-interpreter "$func" && \
        just build-docker-go "$func"'
    @echo "Building all artifacts for Rust functions..."
    find ./functions/languages/rust/*/ -maxdepth 0 -type d 2>/dev/null | xargs -I {} bash -c '\
        func=$(basename "{}"); \
        echo "==> Rust: $func"; \
        just build-jit-rust "$func" && \
        just build-aot "$func" && \
        just build-interpreter "$func"'

############################
# Build Docker
############################

# build all go functions
build-docker-all:
    find ./functions/go/*/ -maxdepth 0 -type d | xargs -I {} bash -c 'just build-docker-go $(basename "{}")'

# build a single go function
build-docker-go function_name="sieb_go":
    docker build -t hyperfaas-{{function_name}} -f ./docker/function.Dockerfile --build-arg FUNCTION_NAME="{{function_name}}" .

############################
# Build Go Plugin
############################

build-plugin method="echo":
    docker run -v $(pwd)/:/app hyperfaas-compiler -mode native -function {{method}}


############################
# Build WASM
############################

build-jit-go function="echo":
    echo "Building Go WASM module (functions/webassembly/JIT/{{function}}.wasm)..."
    GOOS=wasip1 GOARCH=wasm go build -ldflags "-s -w" -o functions/webassembly/JIT/{{function}}.wasm ./functions/languages/go/{{function}}/main.go

build-jit-rust function="sieb_rust":
    echo "Building Rust WASM module (functions/webassembly/JIT/{{function}}.wasm)..."
    cargo build --manifest-path ./functions/languages/rust/{{function}}/Cargo.toml --target wasm32-wasip1 --release
    cp ./functions/languages/rust/{{function}}/target/wasm32-wasip1/release/{{function}}.wasm functions/webassembly/JIT/{{function}}.wasm


# You can only build AoT functions, if you already built it using JIT
build-aot method="echo":
    docker run -v $(pwd)/:/app hyperfaas-compiler -mode AoT -function {{method}}

# You can only build interpreted functions, if you already built it using JIT
build-interpreter method="sieb_rust":
    docker run -v $(pwd)/:/app hyperfaas-compiler -mode Interpreter -function {{method}}


############################
# Image Store
############################

imagestore-uploadAll:
     go run ../cmd/hyperfaas-cli image uploadAll

imagestore-deleteAll:
     go run ../cmd/hyperfaas-cli image deleteAll

imagestore-list:
     go run ../cmd/hyperfaas-cli image list


############################
# Running Stuff
############################

run-local-worker:
    @echo "Running local worker"
    go run cmd/worker/main.go --address=0.0.0.0:50051 --runtime=fake --log-level=info --log-format=dev --auto-remove=true --containerized=false --etcd-endpoint=localhost:2379

run-local-leaf:
    @echo "Running local leaf"
    go run cmd/leaf/main.go --address=0.0.0.0:50050 --log-level=info --log-format=dev --worker-addr=127.0.0.1:50051 --etcd-endpoint=localhost:2379


############################
# Testing Stuff
############################

test tag="unit" color="false" *FLAGS:
    if [ "{{color}}" = "true" ]; then GOTEST_PALETTE="red,green" GOTEST_SKIPNOTESTS="true" gotest ./... -tags={{tag}} {{FLAGS}}; fi
    if [ "{{color}}" = "false" ]; then go test ./... -tags={{tag}} {{FLAGS}} 2>&1 | grep -v 'no test files'; fi

############################
# Misc. Stuff
############################
# Update all go deps
update-deps:
    go get -u ./...
    go mod tidy

lint *FLAGS:
    golangci-lint run {{FLAGS}}

# Start tmux log viewer
tmux-logs:
    ./test/scripts/monitor-logs.sh