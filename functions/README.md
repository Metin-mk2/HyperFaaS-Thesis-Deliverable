# HyperFaaS Functions

This directory contains different images of simple functions.
Currently, if you want to create a new function, just copy-paste one of the existing functions and modify it.

As there is no trivial way to build the containers, run/look at the justfile for instructions on how to build them.

# Go Functions

Every subfolder of the `go` directory is a separate function.
As we do provide multiple runtimes and Go and Rust functions, you can choose your compilation target as follows:
- Build all docker images for every language, runtime, and mode: `just build-all`
- Build Docker images: `just build-docker-go <function-name>`
- Build Go Plugins: `just build-plugin <function-name>`
- Build WebAssembly module Just-In-Time (JIT) from Go: `just build-jit-go <function-name>`
- Build WebAssembly module Just-In-Time (JIT) from Rust: `just build-jit-rust <function-name>`
- Build WebAssembly module Ahead-of-Time (AoT): `just build-aot <function-name>`
- Build WebAssembly module with Interpreter: `just build-interpreter <function-name>`


