package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"encoding/json"

	etcd_metadata "github.com/3s-rg-codes/HyperFaaS/pkg/metadata"
	commonpb "github.com/3s-rg-codes/HyperFaaS/proto/common"
	leafpb "github.com/3s-rg-codes/HyperFaaS/proto/leaf"
	workerpb "github.com/3s-rg-codes/HyperFaaS/proto/worker"
	"github.com/urfave/cli/v3"
	"google.golang.org/grpc"

	"google.golang.org/grpc/credentials/insecure"
)

var dataFlag = &cli.StringFlag{
	Name: "data",
	Usage: `data to be passed to the function.
	JSON object that matches the proto request:
		- use normal JSON values for numbers/strings/bools,
		- nested objects for nested messages,
		- arrays for repeated fields,
		- and base64-encoded strings for bytes fields.`,
	Value:   "",
	Aliases: []string{"d"},
}

var globalTimeoutFlag = &cli.DurationFlag{
	Name:    "timeout",
	Usage:   "example: 30s, 1m, 1h",
	Aliases: []string{"t"},
	Value:   30 * time.Second,
}

var etcdEndpointsFlag = &cli.StringSliceFlag{
	Name:  "etcd-endpoint",
	Usage: "Etcd endpoint (repeatable)",
	Value: []string{"localhost:2379"},
}

var metadataPrefixFlag = &cli.StringFlag{
	Name:  "metadata-prefix",
	Usage: "Etcd key prefix for function metadata",
	Value: etcd_metadata.DefaultPrefix,
}

var metadataDialTimeoutFlag = &cli.DurationFlag{
	Name:  "metadata-dial-timeout",
	Usage: "Dial timeout when connecting to etcd",
	Value: etcd_metadata.DefaultDialTimeout,
}

func main() {
	cmd := &cli.Command{
		Name:  "hyperfaas-cli",
		Usage: "talk to the HyperFaaS API",
		Commands: []*cli.Command{
			{
				Name:    "worker",
				Aliases: []string{"w"},
				Usage:   "talk to the worker API",
				Flags: []cli.Flag{
					&cli.StringFlag{
						Name:  "address",
						Value: "localhost:50051",
						Usage: "address of the worker",
					},
				},
				Commands: []*cli.Command{
					{
						Name:      "start",
						Usage:     "start a function",
						ArgsUsage: "function ID",
						Action: func(ctx context.Context, cmd *cli.Command) error {
							funcID := cmd.Args().Get(0)
							timeout := cmd.Duration("timeout")

							client, _, err := createWorkerClient(cmd.String("address"))
							if err != nil {
								return err
							}
							id, err := StartFunction(client, funcID, timeout)
							if err != nil {
								return err
							}
							fmt.Printf("%v\n", id)
							return nil
						},
					},
					{
						Name:      "stop",
						Usage:     "stop a function",
						ArgsUsage: "function ID",
						Action: func(ctx context.Context, cmd *cli.Command) error {
							funcID := cmd.Args().Get(0)
							timeout := cmd.Duration("timeout")

							client, _, err := createWorkerClient(cmd.String("address"))
							if err != nil {
								return err
							}
							id, err := StopInstance(client, funcID, timeout)
							if err != nil {
								return err
							}
							fmt.Printf("%v\n", id)
							return nil
						},
					},
					{
						Name:      "status",
						Usage:     "read the status update stream",
						ArgsUsage: "node ID",
						Flags: []cli.Flag{
							&cli.DurationFlag{
								Name:  "duration",
								Usage: "duration of the stream",
								Value: 10 * time.Second,
							},
						},
						Action: func(ctx context.Context, cmd *cli.Command) error {
							funcID := cmd.Args().Get(0)
							duration := cmd.Duration("duration")
							timeout := cmd.Duration("timeout")

							client, _, err := createWorkerClient(cmd.String("address"))
							if err != nil {
								return err
							}
							err = ReadStatusUpdateStream(client, funcID, duration, timeout)
							if err != nil {
								return err
							}
							return nil
						},
					},
					{
						Name:      "metrics",
						Usage:     "get resource usage metrics",
						ArgsUsage: "node ID",

						Action: func(ctx context.Context, cmd *cli.Command) error {
							timeout := cmd.Duration("timeout")
							nodeID := cmd.Args().Get(0)
							client, _, err := createWorkerClient(cmd.String("address"))
							if err != nil {
								return err
							}
							err = GetWorkerMetrics(client, nodeID, timeout)
							if err != nil {
								return err
							}
							return nil
						},
					},
				},
			},
			{
				Name:  "function",
				Usage: "manage function metadata in etcd",
				Commands: []*cli.Command{
					{
						Name:      "create",
						Usage:     "create function metadata from an image tag",
						ArgsUsage: "image tag",
						Flags: []cli.Flag{
							cpuPeriodFlag,
							cpuQuotaFlag,
							memoryFlag,
							maxConcurrencyFlag,
							functionTimeoutFlag,
							runtimeFlag,
							modeFlag,
						},
						Action: func(ctx context.Context, cmd *cli.Command) error {
							imageTag := cmd.Args().Get(0)
							if imageTag == "" {
								return errors.New("image tag is required")
							}

							metaClient, err := createMetadataClient(cmd)
							if err != nil {
								return err
							}
							defer func() {
								if err := metaClient.Close(); err != nil {
									log.Printf("warning: failed to close metadata client: %v", err)
								}
							}()

							req, err := buildFunctionRequest(cmd, imageTag)
							if err != nil {
								return err
							}

							opTimeout := cmd.Duration("timeout")
							if opTimeout <= 0 {
								opTimeout = 30 * time.Second
							}
							opCtx, cancel := context.WithTimeout(ctx, opTimeout)
							defer cancel()

							id, err := metaClient.PutFunction(opCtx, req)
							if err != nil {
								return err
							}
							fmt.Printf("Created function metadata. Function id: %s\n", id)
							return nil
						},
					},
					{
						Name:      "update",
						Usage:     "update function metadata",
						ArgsUsage: "function ID",
						Flags: []cli.Flag{
							&cli.StringFlag{
								Name:  "image-tag",
								Usage: "new image tag (optional)",
							},
							cpuPeriodFlag,
							cpuQuotaFlag,
							memoryFlag,
							maxConcurrencyFlag,
							functionTimeoutFlag,
							modeFlag,
							runtimeFlag,
						},
						Action: func(ctx context.Context, cmd *cli.Command) error {
							functionID := cmd.Args().Get(0)
							if functionID == "" {
								return errors.New("function ID is required")
							}

							metaClient, err := createMetadataClient(cmd)
							if err != nil {
								return err
							}
							defer func() {
								if err := metaClient.Close(); err != nil {
									log.Printf("warning: failed to close etcd-metadata client: %v", err)
								}
							}()

							opTimeout := cmd.Duration("timeout")
							if opTimeout <= 0 {
								opTimeout = 30 * time.Second
							}
							opCtx, cancel := context.WithTimeout(ctx, opTimeout)
							defer cancel()

							req, err := buildUpdateRequest(cmd, metaClient, opCtx, functionID)
							if err != nil {
								return err
							}

							if err := metaClient.PutFunctionWithID(opCtx, functionID, req); err != nil {
								return err
							}

							fmt.Printf("Updated function etcd-metadata for %s\n", functionID)
							return nil
						},
					},
					{
						Name:      "delete",
						Usage:     "delete function etcd-metadata",
						ArgsUsage: "function ID",
						Action: func(ctx context.Context, cmd *cli.Command) error {
							functionID := cmd.Args().Get(0)
							if functionID == "" {
								return errors.New("function ID is required")
							}

							metaClient, err := createMetadataClient(cmd)
							if err != nil {
								return err
							}
							defer func() {
								if err := metaClient.Close(); err != nil {
									log.Printf("warning: failed to close etcd-metadata client: %v", err)
								}
							}()

							opTimeout := cmd.Duration("timeout")
							if opTimeout <= 0 {
								opTimeout = 30 * time.Second
							}
							opCtx, cancel := context.WithTimeout(ctx, opTimeout)
							defer cancel()

							if err := metaClient.DeleteFunction(opCtx, functionID); err != nil {
								return err
							}
							fmt.Printf("Deleted function etcd-metadata for %s\n", functionID)
							return nil
						},
					},
				},
			},
			{
				Name:    "leaf",
				Usage:   "talk to the leaf API",
				Aliases: []string{"lf"},
				Flags: []cli.Flag{
					&cli.StringFlag{
						Name:  "address",
						Value: "localhost:50050",
					},
				},
				Commands: []*cli.Command{
					{
						Name:      "call",
						Usage:     "call a function",
						ArgsUsage: "function ID",
						Flags: []cli.Flag{
							dataFlag,
						},
						Action: func(ctx context.Context, cmd *cli.Command) error {
							funcID := cmd.Args().Get(0)
							data := []byte(cmd.String("data"))
							timeout := cmd.Duration("timeout")

							client, _, err := createLeafClient(cmd.String("address"))
							if err != nil {
								return err
							}
							response, err := ScheduleCall(client, funcID, data, timeout)
							if err != nil {
								return err
							}
							fmt.Printf("%v\n", string(response))
							return nil
						},
					},
				},
			},
			{
				Name:  "proxy",
				Usage: "talk to the HAProxy gateway",
				Flags: []cli.Flag{
					&cli.StringFlag{
						Name:  "address",
						Value: "localhost:50050",
					},
				},
				Commands: []*cli.Command{
					{
						Name:      "call",
						Usage:     "call a function",
						ArgsUsage: "function ID",
						Flags: []cli.Flag{
							dataFlag,
						},
						Action: func(ctx context.Context, cmd *cli.Command) error {
							funcID := cmd.Args().Get(0)
							if funcID == "" {
								return errors.New("function ID is required")
							}
							data := []byte(cmd.String("data"))
							timeout := cmd.Duration("timeout")

							client, conn, err := createProxyClient(cmd.String("address"))
							if err != nil {
								return err
							}
							defer func() {
								if err := conn.Close(); err != nil {
									log.Printf("warning: failed to close connection: %v", err)
								}
							}()

							response, err := ScheduleCall(client, funcID, data, timeout)
							if err != nil {
								return err
							}
							fmt.Printf("%v\n", string(response))
							return nil
						},
					},
				},
			},
			{
				Name:  "image",
				Usage: "manage images in the image store",
				Flags: []cli.Flag{
					&cli.StringFlag{
						Name:  "store-address",
						Value: "http://localhost:8080",
						Usage: "address of the image store web server",
					},
				},
				Commands: []*cli.Command{

					{
						Name:  "list",
						Usage: "list all images in the image store",
						Action: func(ctx context.Context, cmd *cli.Command) error {
							storeAddr := cmd.String("store-address")
							return listImages(storeAddr)
						},
					},
					{
						Name:  "uploadAll",
						Usage: "upload all images from local functions/ folder",
						Action: func(ctx context.Context, cmd *cli.Command) error {
							storeAddr := cmd.String("store-address")
							modes := []string{"JIT", "AoT", "native", "Interpreter"}
							extensions := map[string]string{"JIT": ".wasm", "AoT": ".cwasm", "native": ".so", "Interpreter": ".cwasm"}

							for _, mode := range modes {
								dir := filepath.Join("functions", "webassembly", mode)
								if mode == "native" {
									dir = filepath.Join("functions", "native")
								}
								functions, err := os.ReadDir(dir)
								if err != nil {
									continue
								}
								for _, function := range functions {
									if !function.IsDir() && filepath.Ext(function.Name()) == extensions[mode] {
										filePath := filepath.Join(dir, function.Name())
										fmt.Printf("Uploading %s...\n", filePath)
										if err := uploadImage(storeAddr, filePath, function.Name(), mode); err != nil {
											fmt.Printf("Error uploading %s: %v\n", filePath, err)
										}
									}
								}
							}
							fmt.Println("Upload process finished.")
							return nil
						},
					},
					{
						Name:  "deleteAll",
						Usage: "delete all images from the store",
						Action: func(ctx context.Context, cmd *cli.Command) error {
							storeAddr := cmd.String("store-address")
							url := fmt.Sprintf("%s/delete", storeAddr)
							req, err := http.NewRequest(http.MethodDelete, url, nil)
							if err != nil {
								return err
							}
							resp, err := http.DefaultClient.Do(req)
							if err != nil {
								return err
							}
							defer resp.Body.Close()

							if resp.StatusCode != http.StatusOK {
								body, _ := io.ReadAll(resp.Body)
								return fmt.Errorf("deleteAll failed with status %d: %s", resp.StatusCode, string(body))
							}
							fmt.Println("Successfully deleted all images from the store.")
							return nil
						},
					},
				},
			},
		},
		// all sub commands inherit timeout flag
		Flags: []cli.Flag{
			globalTimeoutFlag,
			etcdEndpointsFlag,
			metadataPrefixFlag,
			metadataDialTimeoutFlag,
		},
	}

	if err := cmd.Run(context.Background(), os.Args); err != nil {
		log.Fatal(err)
	}
}

// ScheduleCall schedules a call to a function by talking either to a leaf or gateway (e.g., HAProxy) API. Returns the response data.
func ScheduleCall(client HyperFaaSClient,
	funcID string,
	data []byte,
	timeout time.Duration,
) ([]byte, error) {
	scheduleCallReq := &commonpb.CallRequest{
		FunctionId: funcID,
		Data:       data,
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	scheduleCallResponse, err := client.ScheduleCall(ctx, scheduleCallReq)
	if err != nil {
		fmt.Printf("Error scheduling call: %v", err)
		return nil, err
	}
	if scheduleCallResponse.Error != nil {
		fmt.Printf("Internal error scheduling call: %v\n", scheduleCallResponse.Error)
		return nil, errors.New(scheduleCallResponse.Error.Message)
	}
	return scheduleCallResponse.Data, nil
}

// StartFunction starts a function by talking to the worker API. Returns the instance ID.
func StartFunction(client workerpb.WorkerClient,
	funcID string,
	timeout time.Duration,
) (string, error) {
	startReq := &workerpb.StartRequest{
		FunctionId: funcID,
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	instanceID, err := client.Start(ctx, startReq)
	if err != nil {
		fmt.Printf("Error starting function: %v", err)
		return "", err
	}
	fmt.Printf("Started instance of function with instance id: %v\n", instanceID.InstanceId)
	return instanceID.InstanceId, nil
}

// StopInstance stops an instance of a function by talking to the worker API. Returns the instance ID.
func StopInstance(client workerpb.WorkerClient,
	id string,
	timeout time.Duration,
) (string, error) {
	stopReq := &workerpb.StopRequest{
		InstanceId: id,
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	respInstId, err := client.Stop(ctx, stopReq)
	if err != nil {
		fmt.Printf("Error stopping instance: %v", err)
		return "", err
	}
	return respInstId.InstanceId, nil
}

// ReadStatusUpdateStream reads the status update stream from the worker API for a duration and prints the status updates.
func ReadStatusUpdateStream(client workerpb.WorkerClient,
	nodeId string,
	duration time.Duration,
	timeout time.Duration,
) error {
	statusReq := &workerpb.StatusRequest{
		NodeId: nodeId,
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	stream, err := client.Status(ctx, statusReq)
	if err != nil {
		fmt.Printf("Error getting status: %v\n", err)
		return err
	}
	for {
		select {
		case <-time.After(duration):
			return nil
		case <-ctx.Done():
			return nil
		default:
			statusUpdate, err := stream.Recv()
			if err != nil {
				fmt.Printf("Error getting status: %v\n", err)
				return err
			}
			fmt.Printf("Status update: %#v\n", statusUpdate)
		}
	}
}

// GetWorkerMetrics gets the metrics from the worker API and prints them.
func GetWorkerMetrics(client workerpb.WorkerClient,
	nodeId string,
	timeout time.Duration,
) error {
	metricsReq := &workerpb.MetricsRequest{
		NodeId: nodeId,
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	r, err := client.Metrics(ctx, metricsReq)
	if err != nil {
		fmt.Printf("Error getting metrics: %v\n", err)
		return err
	}
	fmt.Printf("CPU usage: %v%%\n", r.CpuUtilizationPercent)
	fmt.Printf("RAM usage: %v%%\n", r.MemoryUtilizationPercent)
	return nil
}

func createWorkerClient(address string) (workerpb.WorkerClient, *grpc.ClientConn, error) {
	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, nil, err
	}
	return workerpb.NewWorkerClient(conn), conn, nil
}

func createLeafClient(address string) (leafpb.LeafClient, *grpc.ClientConn, error) {
	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, nil, err
	}
	return leafpb.NewLeafClient(conn), conn, nil
}

func createProxyClient(address string) (leafpb.LeafClient, *grpc.ClientConn, error) {
	return createLeafClient(address)
}

func createMetadataClient(cmd *cli.Command) (*etcd_metadata.EtcdClient, error) {
	endpoints := cmd.StringSlice("etcd-endpoint")
	if len(endpoints) == 0 {
		endpoints = []string{"localhost:2379"}
	}

	opts := etcd_metadata.Options{
		Prefix:      cmd.String("etcd-metadata-prefix"),
		DialTimeout: cmd.Duration("etcd-metadata-dial-timeout"),
	}

	return etcd_metadata.NewClient(endpoints, opts, nil)
}

type HyperFaaSClient interface {
	ScheduleCall(context.Context, *commonpb.CallRequest, ...grpc.CallOption) (*commonpb.CallResponse, error)
}

func buildFunctionRequest(cmd *cli.Command, imageTag string) (*commonpb.CreateFunctionRequest, error) {
	if imageTag == "" {
		return nil, errors.New("image tag must not be empty")
	}

	cpuPeriod := cmd.Int64("cpu-period")
	cpuQuota := cmd.Int64("cpu-quota")
	if cpuPeriod <= 0 || cpuQuota <= 0 {
		return nil, errors.New("cpu-period and cpu-quota must be positive")
	}

	memory := cmd.Int64("memory")
	if memory <= 0 {
		return nil, errors.New("memory must be positive")
	}

	maxConcurrency := cmd.Int64("max-concurrency")
	if maxConcurrency <= 0 {
		return nil, errors.New("max-concurrency must be positive")
	}
	if maxConcurrency > math.MaxInt32 {
		return nil, fmt.Errorf("max-concurrency exceeds limit (%d)", math.MaxInt32)
	}

	d := cmd.Duration("function-timeout")
	timeoutSeconds := durationToSeconds(d)
	if timeoutSeconds <= 0 {
		return nil, errors.New("function-timeout must be greater than 0")
	}

	return &commonpb.CreateFunctionRequest{
		Image: &commonpb.Image{Tag: imageTag},
		Config: &commonpb.Config{
			Memory: memory,
			Cpu: &commonpb.CPUConfig{
				Period: cpuPeriod,
				Quota:  cpuQuota,
			},
			MaxConcurrency: int32(maxConcurrency),
			Timeout:        timeoutSeconds,
			Mode:           cmd.String("mode"),
			Runtime:        cmd.String("runtime"),
		},
	}, nil
}

func buildUpdateRequest(cmd *cli.Command, client *etcd_metadata.EtcdClient, ctx context.Context, functionID string) (*commonpb.CreateFunctionRequest, error) {
	meta, err := client.GetFunction(ctx, functionID)
	if err != nil {
		return nil, err
	}

	req := metadataToCreateRequest(meta)
	if req.Image == nil {
		req.Image = &commonpb.Image{}
	}
	if req.Config == nil {
		req.Config = &commonpb.Config{}
	}
	if req.Config.Cpu == nil {
		req.Config.Cpu = &commonpb.CPUConfig{}
	}

	if cmd.IsSet("image-tag") {
		newTag := cmd.String("image-tag")
		if newTag == "" {
			return nil, errors.New("image-tag cannot be empty")
		}
		req.Image.Tag = newTag
	}

	if cmd.IsSet("cpu-period") {
		value := cmd.Int64("cpu-period")
		if value <= 0 {
			return nil, errors.New("cpu-period must be positive")
		}
		req.Config.Cpu.Period = value
	}

	if cmd.IsSet("cpu-quota") {
		value := cmd.Int64("cpu-quota")
		if value <= 0 {
			return nil, errors.New("cpu-quota must be positive")
		}
		req.Config.Cpu.Quota = value
	}

	if cmd.IsSet("memory") {
		value := cmd.Int64("memory")
		if value <= 0 {
			return nil, errors.New("memory must be positive")
		}
		req.Config.Memory = value
	}

	if cmd.IsSet("max-concurrency") {
		mc := cmd.Int64("max-concurrency")
		if mc <= 0 {
			return nil, errors.New("max-concurrency must be positive")
		}
		if mc > math.MaxInt32 {
			return nil, fmt.Errorf("max-concurrency exceeds limit (%d)", math.MaxInt32)
		}
		req.Config.MaxConcurrency = int32(mc)
	}

	if cmd.IsSet("function-timeout") {
		dur := cmd.Duration("function-timeout")
		seconds := durationToSeconds(dur)
		if seconds <= 0 {
			return nil, errors.New("function-timeout must be greater than 0")
		}
		req.Config.Timeout = seconds
	}

	if cmd.IsSet("mode") {
		req.Config.Mode = cmd.String("mode")
	}

	if cmd.IsSet("runtime") {
		req.Config.Runtime = cmd.String("runtime")
	}

	return req, nil
}

func metadataToCreateRequest(meta *etcd_metadata.FunctionMetadata) *commonpb.CreateFunctionRequest {
	req := &commonpb.CreateFunctionRequest{
		Image:  &commonpb.Image{},
		Config: &commonpb.Config{Cpu: &commonpb.CPUConfig{}},
	}

	if meta == nil {
		return req
	}

	if meta.Image != nil {
		req.Image.Tag = meta.Image.GetTag()
	}

	if meta.Config != nil {
		req.Config.Memory = meta.Config.GetMemory()
		req.Config.MaxConcurrency = meta.Config.GetMaxConcurrency()
		req.Config.Timeout = meta.Config.GetTimeout()
		req.Config.Mode = meta.Config.GetMode()
		req.Config.Runtime = meta.Config.GetRuntime()
		if meta.Config.GetCpu() != nil {
			req.Config.Cpu.Period = meta.Config.GetCpu().GetPeriod()
			req.Config.Cpu.Quota = meta.Config.GetCpu().GetQuota()
		}
	}

	return req
}

func uploadImage(storeAddr, filePath, targetName, imageType string) error {
	file, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer file.Close()

	url := fmt.Sprintf("%s/upload/%s/%s", storeAddr, imageType, targetName)
	resp, err := http.Post(url, "application/octet-stream", file)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("upload failed with status %d: %s", resp.StatusCode, string(body))
	}

	fmt.Printf("Successfully uploaded %s as %s\n", filePath, targetName)
	return nil
}

type ImageFileInfo struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type ListImagesResponse struct {
	JIT         []ImageFileInfo `json:"JIT"`
	AoT         []ImageFileInfo `json:"AoT"`
	Native      []ImageFileInfo `json:"native"`
	Interpreter []ImageFileInfo `json:"Interpreter"`
}

func listImages(storeAddr string) error {
	url := fmt.Sprintf("%s/image/", storeAddr)
	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("list failed with status %d", resp.StatusCode)
	}

	var list ListImagesResponse
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return err
	}

	fmt.Println("\\JIT")
	for _, f := range list.JIT {
		fmt.Printf("->%s %.2fMB\n", f.Name, float64(f.Size)/(1024*1024))
	}
	fmt.Println("\n\\AoT")
	for _, f := range list.AoT {
		fmt.Printf("->%s %.2fMB\n", f.Name, float64(f.Size)/(1024*1024))
	}
	fmt.Println("\n\\native")
	for _, f := range list.Native {
		fmt.Printf("->%s %.2fMB\n", f.Name, float64(f.Size)/(1024*1024))
	}
	fmt.Println("\n\\Interpreter")
	for _, f := range list.Interpreter {
		fmt.Printf("->%s %.2fMB\n", f.Name, float64(f.Size)/(1024*1024))
	}

	return nil
}

func durationToSeconds(d time.Duration) int32 {
	if d <= 0 {
		return 0
	}
	return int32(d / time.Second)
}

var functionTimeoutFlag = &cli.DurationFlag{
	Name:  "function-timeout",
	Usage: "Execution timeout for the function (e.g. 30s, 2m)",
	Value: 30 * time.Second,
}

var cpuPeriodFlag = &cli.Int64Flag{
	Name:  "cpu-period",
	Usage: "CPU period for the function",
	Value: 100000,
}

var cpuQuotaFlag = &cli.Int64Flag{
	Name:  "cpu-quota",
	Usage: "CPU quota for the function",
	Value: 50000,
}

var memoryFlag = &cli.Int64Flag{
	Name:  "memory",
	Usage: "Memory limit in bytes",
	Value: 256 * 1024 * 1024,
}

var maxConcurrencyFlag = &cli.Int64Flag{
	Name:  "max-concurrency",
	Usage: "Maximum concurrent requests per function",
	Value: 1500,
}

var modeFlag = &cli.StringFlag{
	Name:  "mode",
	Usage: "Execution mode for the function (AoT, JIT, Interpreter)",
	Value: "AoT",
}

var runtimeFlag = &cli.StringFlag{
	Name:  "runtime",
	Usage: "Runtime for the function (e.g. docker, wasmtime, native)",
	Value: "docker",
}
