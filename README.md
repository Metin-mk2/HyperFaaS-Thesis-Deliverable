# HyperFaaS Thesis Deliverable

This fork of [HyperFaaS](https://github.com/3s-rg-codes/HyperFaaS/) is part of the deliverable of our Thesis 'Exploring Lightweight Virtualization Strategies for FaaS Platforms' by Metin Karagülle at the scalable software systems (3s) research group at TU Berlin.
This fork contains the following contributions:
- A 'Native' runtime which allows users to execute functions as [Go Plugins](https://pkg.go.dev/plugin)
- A [Wasmtime](https://pkg.go.dev/github.com/bytecodealliance/wasmtime-go) integration to run WebAssembly modules in three execution mode: Ahead-of-Time (AoT), Just-In-Time (JIT) and Interpreter
- An Image Store, a simple web server, which allows users and workers to upload and fetch WebAssembly and Native binaries
- A 'Compiler' which creates Go Plugins, AoT-compiled, and Interpreted binaries. The compiler shares the same base image as the worker. 
- Multi-runtime support. HyperFaaS provides the deployment of multiple workers with different runtimes. At function creation, the user must specify the required runtime (and in case of WebAssembly an additional flag for the execution mode) and the Leaf will route request to a compatible worker. 

## Building Functions
Before you can build functions, you have to build the compiler: `just build-compiler`
Every subfolder of the `go` directory is a separate function.
As we do provide multiple runtimes and Go and Rust functions, you can choose your compilation target as follows:
- Build all docker images for every language, runtime, and mode: `just build-all`
- Build Docker images: `just build-docker-go <function-name>`
- Build Go Plugins: `just build-plugin <function-name>`
- Build WebAssembly module Just-In-Time (JIT) from Go: `just build-jit-go <function-name>`
- Build WebAssembly module Just-In-Time (JIT) from Rust: `just build-jit-rust <function-name>`
- Build WebAssembly module Ahead-of-Time (AoT): `just build-aot <function-name>`
- Build WebAssembly module with Interpreter: `just build-interpreter <function-name>`

After you built all functions, you need to start a setup with: `just docker/start-small`.

## Image Store
All runtimes support the usage of an image store. Docker uses a local repository and DockerHub. 
The Native and WebAssembly runtime use the image store or directly the functions in the "/functions" directory.

After starting a HyperFaaS setup, you can interact with the image store with following commands:
- Upload all functions to the image store: `go run ./cmd/hyperfaas-cli image uploadAll`
- Delete all functions from the image store: `go run ./cmd/hyperfaas-cli image deleteAll`
- List all functions which are currently stored in the image store: `go run ./cmd/hyperfaas-cli image list`

Before you deploy and call functions, make sure that the respective function has been uploaded to the image store.

## Deploying Functions

### Docker
```
go run ./cmd/hyperfaas-cli function create hyperfaas-echo:latest --cpu-period 100000 --cpu-quota 50000 --memory $((256*1024*1024)) --function-timeout=45s --runtime=docker
```
### Native
```
go run ./cmd/hyperfaas-cli function create echo --cpu-period 100000 --cpu-quota 50000 --memory $((256*1024*1024)) --function-timeout=45s --runtime=native
```

### WebAssembly
#### AoT:
```
go run ./cmd/hyperfaas-cli function create echo --cpu-period 100000 --cpu-quota 50000 --memory $((256*1024*1024)) --function-timeout=45s --runtime=wasmtime --mode=AoT
```

#### JIT:
```
go run ./cmd/hyperfaas-cli function create echo --cpu-period 100000 --cpu-quota 50000 --memory $((256*1024*1024)) --function-timeout=45s --runtime=wasmtime --mode=JIT
```
#### Interpreter:
```
go run ./cmd/hyperfaas-cli function create echo --cpu-period 100000 --cpu-quota 50000 --memory $((256*1024*1024)) --function-timeout=45s --runtime=wasmtime --mode=Interpreter
```
## Calling Functions
```
go run ./cmd/hyperfaas-cli proxy call <FUNCTION_ID> --data <DATA> --timeout 10s
```
### Prerequisites

- [Go](https://go.dev/doc/install)
- [Docker](https://docs.docker.com/get-docker/)
- [Rust](https://rust-lang.org/tools/install/) (for Rust to WebAssembly compilation)
- [Protoc](https://protobuf.dev/installation/)
    - Then run `go install google.golang.org/protobuf/cmd/protoc-gen-go@latest`
- [Just](https://github.com/casey/just?tab=readme-ov-file#installation)

# HyperFaaS (Original README)

HyperFaaS is a serverless platform with a tree-like load balancing structure. It consists of load balancer nodes that forward calls to worker nodes, which execute serverless functions.
The load balancer nodes that forward calls to worker nodes are called "leaf nodes".
## Architecture

HyperFaaS is composed of the following services:

- **Load Balancer Nodes (HAProxy + Routing Controller)**: receive gRPC traffic and forward calls to the appropriate downstream nodes, which can be other load balancer nodes or leaf nodes.
- **Leaf Nodes**: Scale function instances, and route calls to workers.
- **Worker Nodes**: Execute serverless functions inside containers and stream metrics back to the leaf nodes.
- **etcd**: Stores function metadata (image, resource limits, timeouts, etc.) that is consumed by both leaves and workers.

The platform can be run in two modes:
- **Containerized Mode**: All components run in Docker containers via Compose (`etcd`, workers, leaves, routing controller, HAProxy, ...)
- **Native Mode**: Each component runs directly on the host; make sure an etcd instance is available.



## Getting Started
To get started with HyperFaaS, follow these steps:


> **Note**
> If you are running Windows, we heavily recommend using [WSL](https://learn.microsoft.com/en-us/windows/wsl/install) to run HyperFaaS / justfile commands.
### Setup

1. Clone the repository:
   ```
   git clone https://github.com/3s-rg-codes/HyperFaaS.git
   cd HyperFaaS
   ```

2. Build components and the go functions:
   ```
   just build
   ```

### Running the Platform Locally

#### Containerized Mode

We have three different setups available: small, medium, and large.
To read more about the setups, see [docker/README.md](docker/README.md).
```
# deploy a small setup
just docker/start-small
```


```
# stop it
just docker/down-small
```

#### Native Mode

You can run HyperFaaS on your host by running etcd, haproxy, routing controller, leaf, and worker components separately (not recommended).

### Managing Functions

Function metadata is stored directly in etcd. You can register a new function image and configuration with the CLI:

```
go run ./cmd/hyperfaas-cli function create hyperfaas-hello:latest --cpu-period 100000 --cpu-quota 50000 --memory $((256*1024*1024)) --function-timeout=45s
```

By default the CLI talks to `localhost:2379`; use the global flags `--etcd-endpoint`, `--metadata-prefix`, and `--metadata-dial-timeout` to customise the etcds connection.

## Developing Functions

Currently, HyperFaaS only supports Go as a language for serverless functions. Functions are executed as Docker containers.

To build a Go function:
```
just build-function-go function_name
```

To build all Go functions:
```
just build-functions-go
```
## Development

### Linting

We use [golangci-lint](https://golangci-lint.run/) for linting.
You can run it with:
```
just lint
```


### Testing

There are three Go build tags used for testing:
- unit
- integration
- e2e

Please make sure your editor and tools (such as gopls) are configured to recognize these build tags, or your code may not compile or show errors. For example, in VSCode you can set this in `.vscode/settings.json`:

```
{
    "go.buildTags": ["unit", "integration", "e2e"]
}
```

For the end to end tests, you need to have a running docker compose version of HyperFaaS (small, medium, or large setup).
For more information, see [test/README.md](test/README.md).

```
just test unit

just test integration

just test e2e
```
If you want colored output, install gotest:
```
go install github.com/rakyll/gotest@latest
```

Then you can run the tests with a "true" parameter.
```
# prints with color , verbose output and runs even if cached results are found
just test e2e true -v -count=1
```