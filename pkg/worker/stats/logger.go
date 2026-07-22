package stats

import (
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

var (
	mu        sync.Mutex
	csvWriter *csv.Writer
)

func init() {
	err := Initialize("log/benchmark_metrics.csv")
	if err != nil {
		fmt.Printf("Warning: failed to initialize benchmark logger: %v\n", err)
	}
}

// Initialize sets up the benchmark logger to write to the specified path.
func Initialize(path string) error {
	mu.Lock()
	defer mu.Unlock()

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	// Open file in append mode, create if not exists
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return err
	}

	// If file is new/empty, write header
	stat, err := f.Stat()
	if err == nil && stat.Size() == 0 {
		w := csv.NewWriter(f)
		w.Write([]string{"Timestamp", "Runtime", "Mode", "FunctionID", "Operation", "Duration_us"})
		w.Flush()
	}

	csvWriter = csv.NewWriter(f)
	return nil
}

// LogMetric writes a latency metric to the CSV file.
func LogMetric(runtime, mode, functionID, operation string, duration time.Duration) {
	mu.Lock()
	defer mu.Unlock()

	timestamp := time.Now().UTC().Format(time.RFC3339Nano)
	durationUs := fmt.Sprintf("%d", duration.Microseconds())

	csvWriter.Write([]string{timestamp, runtime, mode, functionID, operation, durationUs})
	csvWriter.Flush()
}
