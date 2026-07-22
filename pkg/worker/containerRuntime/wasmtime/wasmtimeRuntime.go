package wasmtime

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"net/http"

	cr "github.com/3s-rg-codes/HyperFaaS/pkg/worker/containerRuntime"
	"github.com/3s-rg-codes/HyperFaaS/pkg/worker/stats"
	"github.com/3s-rg-codes/HyperFaaS/proto/common"
	"github.com/bytecodealliance/wasmtime-go/v44"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
)

// FetchFromImageStore defines if we should fetch from the image store server
// If false, we use the WASM files in functions/webassembly
const (
	FetchFromImageStore = true
	wasmDir             = "wasm"
)

type WasmtimeRuntime struct {
	workerAddress string
	logger        *slog.Logger
	mu            sync.RWMutex
	functions     map[string]*wasmPool
}

type wasmPool struct {
	funcId string
	module *wasmtime.Module
	config *common.Config
	logger *slog.Logger
	engine *wasmtime.Engine
	linker *wasmtime.Linker

	mu            sync.Mutex
	cond          *sync.Cond
	instances     map[string]*wasmInstance // All instances. map instance id -> instance
	idleInstances Stack                    // All instances with idle = true
	isClosed      bool
}

type wasmInstance struct {
	mu         sync.Mutex
	instanceId string

	//Every wasmInstance holds its own store
	//This is done, so that every instance can hold its own memLimit and
	//for concurrency purposes
	store *wasmtime.Store

	//Data passing via our shared-memory approach
	memory     *wasmtime.Memory
	allocateFn *wasmtime.Func
	processFn  *wasmtime.Func
	deallocFn  *wasmtime.Func

	lastUsed time.Time
}

// We use a stack data structure to hold idle instances
// This way, we can remove idle instances after a set timeout
type Stack []*wasmInstance

func (s *Stack) Push(x *wasmInstance) {
	*s = append(*s, x)
}

func (s *Stack) Pop() (*wasmInstance, bool) {
	if len(*s) == 0 {
		return nil, false
	}
	idx := len(*s) - 1
	val := (*s)[idx]
	*s = (*s)[:idx]
	return val, true
}

// All pairs of engines and linkers
// All AoT and JIT functions share one pair of engines and linkers
// All Interpreted functions share one pair of engines and linkers
// In total: 2 pairs of engines and linkers
var (
	engines   = make(map[string]*wasmtime.Engine)
	linkers   = make(map[string]*wasmtime.Linker)
	enginesMu sync.Mutex
)

func NewWasmtimeRuntime(workerAddress string, logger *slog.Logger) *WasmtimeRuntime {
	fmt.Println("Starting WebAssembly Runtime")
	if err := os.Mkdir(wasmDir, 0755); err != nil {
		logger.Error("failed to create WASM directory", "error", err)
	}

	err := createEngineAndLinker(logger)
	if err != nil {
		logger.Error("failed to create engine and linker", "error", err)
	}

	return &WasmtimeRuntime{
		workerAddress: workerAddress,
		logger:        logger.With("component", "wasmtime_runtime"),
		functions:     make(map[string]*wasmPool),
	}
}

func createEngineAndLinker(logger *slog.Logger) (err error) {
	enginesMu.Lock()
	defer enginesMu.Unlock()

	//Create AoT/JIT engine and linker
	config := wasmtime.NewConfig()
	engine := wasmtime.NewEngineWithConfig(config)
	l := wasmtime.NewLinker(engine)
	engines["AoT/JIT"] = engine
	linkers["AoT/JIT"] = l
	if err := l.DefineWasi(); err != nil {
		return fmt.Errorf("failed to define WASI: %w", err)
	}

	//Create Interpreter engine and linker
	config = wasmtime.NewConfig()
	config.SetTarget("pulley64") // pulley interpreter: https://docs.wasmtime.dev/examples-pulley.html
	engine = wasmtime.NewEngineWithConfig(config)
	l = wasmtime.NewLinker(engine)
	engines["Interpreter"] = engine
	linkers["Interpreter"] = l
	if err := l.DefineWasi(); err != nil {
		return fmt.Errorf("failed to define WASI: %w", err)
	}

	logger.Info("Created Engines")
	return nil
}

func (w *WasmtimeRuntime) Start(ctx context.Context, functionID string, imageTag string, config *common.Config) (cr.Container, error) {
	functionID = functionID[:12]
	mode := config.Mode
	if mode == "" {
		mode = "AoT"
	}
	w.logger.Info("Starting Wasmtime runtime Pool", "id", functionID, "mode", mode)

	w.mu.RLock()
	pool, ok := w.functions[functionID]
	w.mu.RUnlock()

	if !ok {

		ext := ""
		if mode == "AoT" || mode == "Interpreter" {
			ext = ".cwasm"
		} else {
			ext = ".wasm"
		}

		var wasmPath string

		startLoading := time.Now()

		if FetchFromImageStore {
			wasmPath = filepath.Join(wasmDir, imageTag+ext)
			if _, err := os.Stat(wasmPath); os.IsNotExist(err) {
				if err := w.fetchFromImageStore(ctx, mode, imageTag+ext, wasmPath); err != nil {
					return cr.Container{}, fmt.Errorf("failed to fetch WASM module from image store: %w", err)
				}
			}
		} else {
			wasmPath = filepath.Join("functions", "webassembly", mode, imageTag+ext)
			if _, err := os.Stat(wasmPath); os.IsNotExist(err) {
				return cr.Container{}, fmt.Errorf("local WASM file %s not found: %w", wasmPath, err)
			}
			w.logger.Info("Using local WASM module", "wasmPath", wasmPath)
		}

		stats.LogMetric("wasmtime", mode, functionID, "Loading", time.Since(startLoading))

		startProvisioning := time.Now()
		err := w.provisionModule(functionID, wasmPath, config)
		w.logger.Info("Provisioning "+mode+":", time.Since(startProvisioning))
		stats.LogMetric("wasmtime", mode, functionID, "Provisioning", time.Since(startProvisioning))

		if err != nil {
			return cr.Container{}, fmt.Errorf("failed to load module: %w", err)
		}

		w.mu.RLock()
		pool = w.functions[functionID]
		w.mu.RUnlock()
	}
	pool.mu.Lock()
	pool.config = config
	pool.mu.Unlock()

	return cr.Container{
		Id:         functionID,
		Name:       "wasmtime-" + strings.ToLower(mode) + "-" + functionID,
		InternalIP: w.workerAddress,
		ExternalIP: w.workerAddress,
	}, nil
}

// provisionModule provisions the module and creates a new pool
func (w *WasmtimeRuntime) provisionModule(functionID string, path string, config *common.Config) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	mode := config.GetMode()
	if mode == "" {
		mode = "AoT"
	}

	engineKey := "AoT/JIT"
	if mode == "Interpreter" {
		engineKey = "Interpreter"
	}

	engine := engines[engineKey]
	linker := linkers[engineKey]

	var module *wasmtime.Module
	var err error

	if mode == "AoT" || mode == "Interpreter" {
		module, err = wasmtime.NewModuleDeserializeFile(engine, path)
	} else {
		module, err = wasmtime.NewModuleFromFile(engine, path)
	}

	if err != nil {
		return fmt.Errorf("failed to load wasmtime module: %w", err)
	}

	os.Remove(path)

	p := &wasmPool{
		funcId:        functionID,
		module:        module,
		logger:        w.logger,
		engine:        engine,
		linker:        linker,
		instances:     make(map[string]*wasmInstance),
		idleInstances: Stack{},
		isClosed:      false,
	}
	p.cond = sync.NewCond(&p.mu)

	w.functions[functionID] = p

	//TODO: make timeout part of config
	go p.stopIdleInstances(10 * time.Second)

	return nil
}

// removes idle instances from function pool to save memory
func (p *wasmPool) stopIdleInstances(timeout time.Duration) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for range ticker.C {
		p.mu.Lock()
		if p.isClosed {
			p.mu.Unlock()
			return
		}

		var newIdleInstances Stack
		for _, inst := range p.idleInstances {
			if time.Since(inst.lastUsed) > timeout {
				p.stopInstance(inst)
				p.logger.Info("Removed idle WASM instance", "instance_id", inst.instanceId, "funcID", p.funcId)
			} else {
				newIdleInstances = append(newIdleInstances, inst)
			}
		}
		p.idleInstances = newIdleInstances
		p.mu.Unlock()
	}
}

func (p *wasmPool) stopInstance(inst *wasmInstance) {
	delete(p.instances, inst.instanceId)
	inst.memory = nil
	inst.allocateFn = nil
	inst.processFn = nil
	inst.deallocFn = nil
	inst.store = nil
}

// Get WebAssembly binaries from image store
func (w *WasmtimeRuntime) fetchFromImageStore(ctx context.Context, mode, fileName, destPath string) error {
	storeAddr := os.Getenv("IMAGE_STORE_ADDRESS")
	if storeAddr == "" {
		storeAddr = "http://localhost:8080"
	}

	url := fmt.Sprintf("%s/image/%s/%s", storeAddr, mode, fileName)
	w.logger.Info("Fetching module from image store", "url", url)

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("failed to fetch from image store: status %d", resp.StatusCode)
	}

	out, err := os.Create(destPath)
	if err != nil {
		return err
	}
	defer out.Close()

	_, err = io.Copy(out, resp.Body)
	return err
}

func (p *wasmPool) createInstance() (*wasmInstance, error) {

	var memory *wasmtime.Memory
	var allocateFn, processFn, deallocFn *wasmtime.Func
	store := wasmtime.NewStore(p.engine)

	// Enforce memory limit
	store.Limiter(p.config.Memory, -1, 1, -1, 1)

	wasiConfig := wasmtime.NewWasiConfig()

	wasiConfig.SetArgv([]string{"module"})
	store.SetWasi(wasiConfig)

	instance, err := p.linker.Instantiate(store, p.module)

	if err != nil {
		return nil, fmt.Errorf("instantiation failed: %w", err)
	}

	//https://pkg.go.dev/github.com/bytecodealliance/wasmtime-go#example-Memory
	memory = instance.GetExport(store, "memory").Memory()
	if memory == nil {
		return nil, fmt.Errorf("module missing memory export")
	}

	allocateExport := instance.GetExport(store, "allocate")
	if allocateExport == nil || allocateExport.Func() == nil {
		return nil, fmt.Errorf("WebAssembly binary does not export an allocate function")
	}
	allocateFn = allocateExport.Func()

	processExport := instance.GetExport(store, "process")
	if processExport == nil || processExport.Func() == nil {
		return nil, fmt.Errorf("WebAssembly binary does not export an process function")
	}
	processFn = processExport.Func()

	deallocateExport := instance.GetExport(store, "deallocate")
	if deallocateExport == nil || deallocateExport.Func() == nil {
		return nil, fmt.Errorf("WebAssembly binary does not export an deallocate function")
	}
	deallocFn = deallocateExport.Func()

	// Go functions need to get initialized: https://pkg.go.dev/github.com/bytecodealliance/wasmtime-go#WasiConfig
	startExport := instance.GetExport(store, "_start")
	if startExport != nil && startExport.Func() != nil {
		_, err := startExport.Func().Call(store)
		if err != nil && !strings.Contains(err.Error(), "exit status 0") {
			p.logger.Error("WASM initialization failed", "error", err)
		}
	}

	instanceUUID, _ := uuid.NewUUID()
	instanceID := instanceUUID.String()[:12]

	res := &wasmInstance{
		instanceId: instanceID,
		store:      store,
		memory:     memory,
		allocateFn: allocateFn,
		processFn:  processFn,
		deallocFn:  deallocFn,
		lastUsed:   time.Now(),
	}

	return res, nil
}

// returns an idle instance
// if no idle instance exists and maxConcurrency is not reached: create new instance
// else: wait until an instance is idle
func (p *wasmPool) getInstance() (*wasmInstance, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	for {
		if p.isClosed {
			return nil, fmt.Errorf("wasm pool for %s is closed", p.funcId)
		}

		// Check if there is an idle instance
		inst, ok := p.idleInstances.Pop()
		if ok {
			return inst, nil
		}

		// Create new instance if instance limit is not reached
		if len(p.instances) < int(p.config.MaxConcurrency) {
			start := time.Now()
			p.logger.Info("Creating WASM Instance:", "funcID", p.funcId)

			inst, err := p.createInstance()

			p.logger.Info("Instantiation Time:", "time", time.Since(start), "funcID", p.funcId)
			stats.LogMetric("wasmtime", p.config.Mode, p.funcId, "Instantiation", time.Since(start))

			if err != nil {
				return nil, fmt.Errorf("can not create instance: %w", err)
			}
			p.instances[inst.instanceId] = inst
			return inst, nil
		}

		p.cond.Wait()
	}
}

// The following functions are our shared-memory approach, which is elaborated in section 4.5.3 in our thesis
// We enumerate our steps, just like we did in our thesis
// Step 4 and 5 are in pkg/worker/functionRuntimeInterface/go_wasm.go
func (w *WasmtimeRuntime) Invoke(ctx context.Context, functionID string, req *common.CallRequest) (*common.CallResponse, error) {

	functionID = functionID[:12]
	w.mu.RLock()
	pool, ok := w.functions[functionID]
	w.mu.RUnlock()

	if !ok {
		w.logger.Error("Function not found", "function_id", functionID)
		return nil, fmt.Errorf("function %s not found", functionID)
	}

	//1. Step: Get idle instance
	inst, err := pool.getInstance()

	if err != nil {
		w.logger.Error("No active Instance", "function_id", functionID, "idleInstances")
		return nil, err
	}

	resp, err := inst.ExecuteCall(ctx, req, w.logger)
	if err != nil {
		w.logger.Error("Could not execute wasm", "function_id", functionID, "error", err)
	}

	inst.lastUsed = time.Now()

	//Push instance on idle instance stack
	pool.mu.Lock()
	if !pool.isClosed {
		pool.idleInstances.Push(inst)
		pool.cond.Signal()
	}
	pool.mu.Unlock()

	return resp, err
}

func (i *wasmInstance) ExecuteCall(ctx context.Context, req *common.CallRequest, logger *slog.Logger) (*common.CallResponse, error) {

	// 2. Serialize request
	reqBytes, err := proto.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	reqLen := int32(len(reqBytes))

	i.mu.Lock()
	defer i.mu.Unlock()

	// Allocate memory with length 'reqLen'
	allocRes, err := i.allocateFn.Call(i.store, reqLen)
	if err != nil {
		return nil, fmt.Errorf("failed to call allocate: %w", err)
	}
	reqPtr := allocRes.(int32)

	// Write request bytes to WASM memory
	memData := i.memory.UnsafeData(i.store)
	if int(reqPtr)+int(reqLen) > len(memData) {
		return nil, fmt.Errorf("allocated memory out of bounds")
	}
	copy(memData[reqPtr:reqPtr+reqLen], reqBytes)

	// 3. Call process function and pass memory pointer and length
	// Steps 4 and 5 are in: pkg/worker/functionRuntimeInterface/go_wasm.go
	procRes, err := i.processFn.Call(i.store, reqPtr, reqLen)
	if err != nil {
		return nil, fmt.Errorf("failed to call process: %w", err)
	}

	// 6. The guest module returns one 64bit value
	// the first 32bit value is the memory pointer to the response data
	// the second half represents the length of the response
	procResInt := procRes.(int64)
	resVal := uint64(procResInt)
	respPtr := uint32(resVal >> 32)
	respLen := uint32(resVal & 0xFFFFFFFF)

	// 7. the host uses the pointer and length to read the raw bytes directly from
	//the guest’s linear memor
	memData = i.memory.UnsafeData(i.store)
	if int(respPtr)+int(respLen) > len(memData) {
		return nil, fmt.Errorf("response memory out of bounds")
	}
	respBytes := make([]byte, respLen)
	copy(respBytes, memData[respPtr:respPtr+respLen])

	// Deallocate memory for the request and response data in the guest module
	_, err = i.deallocFn.Call(i.store, reqPtr, reqLen)
	if err != nil {
		logger.Error("failed to deallocate request memory", "error", err)
	}
	_, err = i.deallocFn.Call(i.store, int32(respPtr), int32(respLen))
	if err != nil {
		logger.Error("failed to deallocate response memory", "error", err)
	}

	// Deserialize response
	resp := &common.CallResponse{}
	if err := proto.Unmarshal(respBytes, resp); err != nil {
		return nil, fmt.Errorf("failed to unmarshal response: %w", err)
	}

	return resp, nil
}

// Removes a function Pool with all instances
func (w *WasmtimeRuntime) Stop(ctx context.Context, instanceID string) error {
	w.logger.Info("stopping instance", "instance_id", instanceID)
	w.mu.Lock()
	defer w.mu.Unlock()

	if pool, ok := w.functions[instanceID]; ok {
		pool.mu.Lock()
		pool.isClosed = true
		count := 0
		w.logger.Info("Number instances", len(pool.instances))
		for _, inst := range pool.instances {
			count++
			pool.stopInstance(inst)
		}
		pool.idleInstances = nil

		w.logger.Info("Number of instances stopped:", count)
		pool.module.Close()
		pool.mu.Unlock()

		delete(w.functions, instanceID)
		debug.FreeOSMemory()
	}
	w.logger.Info("Number Pools after", len(w.functions))

	return nil
}

func (w *WasmtimeRuntime) ContainerExists(ctx context.Context, instanceID string) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	_, ok := w.functions[instanceID]
	return ok
}

func (w *WasmtimeRuntime) MonitorContainer(ctx context.Context, instanceId string, functionId string) (cr.ContainerEvent, error) {
	<-ctx.Done()
	return cr.ContainerEventExit, nil
}

func (w *WasmtimeRuntime) RemoveImage(ctx context.Context, imageID string) error {
	return nil
}

func (w *WasmtimeRuntime) ContainerStats(ctx context.Context, containerID string) (<-chan cr.ContainerStats, <-chan error) {
	stats := make(chan cr.ContainerStats)
	errs := make(chan error)
	go func() {
		defer close(stats)
		defer close(errs)
		<-ctx.Done()
	}()
	return stats, errs
}
