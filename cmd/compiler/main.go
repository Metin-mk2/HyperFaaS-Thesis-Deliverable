package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"

	_ "github.com/3s-rg-codes/HyperFaaS/pkg/worker/functionRuntimeInterface"
	"github.com/bytecodealliance/wasmtime-go/v44"
)

func main() {
	mode := flag.String("mode", "", "compilation target. options: (native, AoT, Interpreter)")
	functionName := flag.String("function", "", "name of the function")
	flag.Parse()

	if !(*mode == "native" || *mode == "AoT" || *mode == "Interpreter") {
		fmt.Println("Invalid mode. Options: native, AoT, Interpreter")
		return
	}

	dirs := []string{
		"functions/native",
		"functions/webassembly",
		"functions/webassembly/AoT",
		"functions/webassembly/Interpreter",
		"functions/webassembly/JIT",
	}

	for _, dir := range dirs {
		err := os.MkdirAll(dir, 0755)
		if err != nil {
			log.Fatal("Failed creating folders", err)
		}
	}

	var inPath, outPath string
	var err error
	switch *mode {
	case "native":
		inPath, err = filepath.Abs(filepath.Join("functions", "languages", "go", *functionName, "main.go"))
		outPath, err = filepath.Abs(filepath.Join("functions", "native", *functionName+".so"))
		handleNativeMode(inPath, outPath)
	case "AoT":
		inPath, err = filepath.Abs(filepath.Join("functions", "webassembly", "JIT", *functionName+".wasm"))
		outPath, err = filepath.Abs(filepath.Join("functions", "webassembly", "AoT", *functionName+".cwasm"))
		handleAoTMode(inPath, outPath)
	default:
		inPath, err = filepath.Abs(filepath.Join("functions", "webassembly", "JIT", *functionName+".wasm"))
		outPath, err = filepath.Abs(filepath.Join("functions", "webassembly", "Interpreter", *functionName+".cwasm"))
		handleInterpreterMode(inPath, outPath)
	}

	if err != nil {
		log.Fatal(err)
	}
}

// Creates an Ahead-of-Time (AoT) compiled WebAssembly module and saves it in functions/webassembly/AoT
// Expects a Just-In-Time (JIT) compiled module in functions/webassembly/JIT with same name (see Justfile)
func handleAoTMode(inPath, outPath string) {
	wasmBytes, err := os.ReadFile(inPath)
	if err != nil {
		log.Fatalf("Error reading wasm file from %s: %v", inPath, err)
	}

	engine := wasmtime.NewEngine()
	module, err := wasmtime.NewModule(engine, wasmBytes)

	if err != nil {
		log.Fatalf("Error compiling module: %v", err)
	}
	defer module.Close()

	AoTBytes, err := module.Serialize()
	if err != nil {
		log.Fatalf("Error serializing module: %v", err)
	}

	if err := os.WriteFile(outPath, AoTBytes, 0644); err != nil {
		log.Fatalf("Error writing .cwasm file: %v", err)
	}
	fmt.Printf("SUCCESS: Saved AOT module to %s\n", outPath)
}

// Creates an interpreted WebAssembly module in pulley format and saves it in functions/webassembly/Interpreter
// Expects a Just-In-Time (JIT) compiled module in functions/webassembly/JIT with same name (see Justfile)
func handleInterpreterMode(inPath, outPath string) {
	wasmBytes, err := os.ReadFile(inPath)
	if err != nil {
		log.Fatalf("Error reading wasm file from %s: %v", inPath, err)
	}

	config := wasmtime.NewConfig()
	if err := config.SetTarget("pulley64"); err != nil {
		log.Fatalf("Error setting pulley64 target: %v", err)
	}
	engine := wasmtime.NewEngineWithConfig(config)

	module, err := wasmtime.NewModule(engine, wasmBytes)
	if err != nil {
		log.Fatalf("Error compiling module: %v", err)
	}
	defer module.Close()

	AoTBytes, err := module.Serialize()
	if err != nil {
		log.Fatalf("Error serializing module: %v", err)
	}

	if err := os.WriteFile(outPath, AoTBytes, 0644); err != nil {
		log.Fatalf("Error writing .cwasm file: %v", err)
	}
	fmt.Printf("SUCCESS: Saved Pulley module to %s\n", outPath)
}

// creates a Go plugin and saves it into functions/native
func handleNativeMode(inPath, outPath string) {
	// Reduce plugin binary size for faster loading: https://medium.com/@AlexanderObregon/go-binary-size-reduction-e5952ea40ec1
	cmd := exec.Command("go", "build", "-buildmode=plugin", "-ldflags", "-s -w", "-o", outPath, inPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		log.Fatalf("Error building main.go: %v\n%s", err, out)
	}
	log.Printf("Build go plugin")
}
