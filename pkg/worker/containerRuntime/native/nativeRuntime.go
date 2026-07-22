package native

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"plugin"
	"runtime/debug"
	"sync"
	"time"

	cr "github.com/3s-rg-codes/HyperFaaS/pkg/worker/containerRuntime"
	"github.com/3s-rg-codes/HyperFaaS/pkg/worker/stats"
	"github.com/3s-rg-codes/HyperFaaS/proto/common"
)

// FetchFromImageStore defines if we should fetch from the image store server
// If false, we use the plugin files in functions/native
const (
	FetchFromImageStore = true
	pluginDir           = "plugins"
	pluginExt           = ".so"
)

type NativeRuntime struct {
	workerAddress string
	logger        *slog.Logger
	mu            sync.RWMutex
	plugins       map[string]*loadedPlugin
}

type loadedPlugin struct {
	handler func(context.Context, *common.CallRequest) (*common.CallResponse, error)
}

func NewNativeRuntime(workerAddress string, logger *slog.Logger) *NativeRuntime {
	logger.Info("Starting Native Runtime")

	if err := os.Mkdir(pluginDir, 0755); err != nil {
		logger.Error("failed to create plugin directory", "error", err)
	}

	return &NativeRuntime{
		workerAddress: workerAddress,
		logger:        logger.With("component", "native_runtime"),
		plugins:       make(map[string]*loadedPlugin),
	}
}

func (n *NativeRuntime) Start(ctx context.Context, functionID string, imageTag string, config *common.Config) (cr.Container, error) {

	n.mu.RLock()
	_, ok := n.plugins[functionID]
	n.mu.RUnlock()

	if !ok {
		var pluginPath string

		if FetchFromImageStore {
			pluginPath = filepath.Join(pluginDir, imageTag+pluginExt)
			if _, err := os.Stat(pluginPath); os.IsNotExist(err) {
				if err := n.fetchFromImageStore(ctx, "native", imageTag+".so", pluginPath); err != nil {
					return cr.Container{}, fmt.Errorf("failed to fetch plugin from image store: %w", err)
				}
			}
		} else {
			pluginPath = filepath.Join("functions", "native", imageTag+pluginExt)
			if _, err := os.Stat(pluginPath); os.IsNotExist(err) {
				return cr.Container{}, fmt.Errorf("local plugin file %s not found: %w", pluginPath, err)
			}
			n.logger.Info("Using local native plugin directly", "pluginPath", pluginPath)
		}

		loadingTime := time.Now()
		err := n.loadPlugin(functionID, pluginPath)
		n.logger.Info("Loaded plugin "+functionID, time.Since(loadingTime))
		stats.LogMetric("native", "", functionID, "Loading", time.Since(loadingTime))
		if err != nil {
			return cr.Container{}, fmt.Errorf("failed to load plugin: %w", err)
		}

	}

	return cr.Container{
		Id:         functionID,
		Name:       "native-" + functionID,
		InternalIP: n.workerAddress,
		ExternalIP: n.workerAddress,
	}, nil
}

// Get Native plugins from image store
func (n *NativeRuntime) fetchFromImageStore(ctx context.Context, mode, fileName, destPath string) error {
	storeAddr := os.Getenv("IMAGE_STORE_ADDRESS")
	if storeAddr == "" {
		storeAddr = "http://localhost:8080"
	}

	url := fmt.Sprintf("%s/image/%s/%s", storeAddr, mode, fileName)
	n.logger.Info("Fetching module from image store", "url", url)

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

// Go's Garbage Collector (GC) can take up to 120s https://go.dev/src/runtime/proc.go
// We force a GC cycle after calling stop in order to return as much memory as soon as possible
func (n *NativeRuntime) Stop(ctx context.Context, instanceID string) error {
	debug.FreeOSMemory()
	return nil
}

func (n *NativeRuntime) MonitorContainer(ctx context.Context, instanceId string, functionId string) (cr.ContainerEvent, error) {
	<-ctx.Done()
	return cr.ContainerEventExit, nil
}

func (n *NativeRuntime) RemoveImage(ctx context.Context, imageID string) error {
	return nil
}

func (n *NativeRuntime) ContainerExists(ctx context.Context, instanceID string) bool {
	n.mu.RLock()
	defer n.mu.RUnlock()
	_, ok := n.plugins[instanceID]
	return ok
}

func (n *NativeRuntime) ContainerStats(ctx context.Context, containerID string) (<-chan cr.ContainerStats, <-chan error) {
	stats := make(chan cr.ContainerStats)
	errs := make(chan error)
	go func() {
		defer close(stats)
		defer close(errs)
		<-ctx.Done()
	}()
	return stats, errs
}

func (n *NativeRuntime) loadPlugin(functionID string, pluginPath string) error {
	n.mu.Lock()
	defer n.mu.Unlock()

	p, err := plugin.Open(pluginPath)

	if err != nil {
		return fmt.Errorf("failed to open plugin: %w", err)
	}

	symbol, err := p.Lookup("Handler")
	if err != nil {
		return fmt.Errorf("Handler symbol not found in plugin: %w", err)
	}

	handler, ok := symbol.(func(context.Context, *common.CallRequest) (*common.CallResponse, error))
	if !ok {
		return fmt.Errorf("Handler has invalid signature in %s", pluginPath)
	}

	lp := &loadedPlugin{
		handler: handler,
	}
	n.plugins[functionID] = lp
	return nil
}

func (n *NativeRuntime) Invoke(ctx context.Context, functionID string, req *common.CallRequest) (a *common.CallResponse, b error) {
	n.mu.RLock()
	lp, ok := n.plugins[functionID]
	n.mu.RUnlock()

	if !ok {
		return nil, fmt.Errorf("function %s not loaded", functionID)
	}

	//Recover go function if routine panics
	//It does not recover if the process itself crashes
	defer func() {
		if r := recover(); r != nil {
			a = nil
			b = fmt.Errorf("Function panic, functionID: %s ", functionID)
		}
	}()

	resp, err := lp.handler(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("failed to invoke function %s: %w", functionID, err)
	}
	return resp, err
}
