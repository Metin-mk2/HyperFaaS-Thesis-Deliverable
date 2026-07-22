package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/3s-rg-codes/HyperFaaS/pkg/worker/functionRuntimeInterface"
	"github.com/3s-rg-codes/HyperFaaS/proto/common"
)

type Input struct {
	Number int `json:"number"`
}

type Output struct {
	Result bool    `json:"IsPrime"`
	Time   float64 `json:"execution_time"`
	Number int     `json:"number"`
}

func main() {
	f := functionRuntimeInterface.New(10)
	f.Ready(Handler)
}

func Handler(ctx context.Context, in *common.CallRequest) (*common.CallResponse, error) {
	start := time.Now()
	var input Input
	if err := json.Unmarshal(in.Data, &input); err != nil {
		return nil, fmt.Errorf("invalid input: %w", err)
	}

	erg := sieveHandler(input.Number)
	time := float64(time.Since(start)) / float64(time.Millisecond)
	res := Output{Result: erg, Time: time, Number: input.Number}
	out, _ := json.Marshal(res)
	return &common.CallResponse{Data: out, Error: nil}, nil
}

func sieveHandler(n int) bool {
	type NumberState struct {
		IsPrime bool
	}

	sieve := make([]NumberState, n+1)

	for i := 2; i <= n; i++ {
		sieve[i].IsPrime = true
	}

	for i := 2; i <= n; i++ {
		if sieve[i].IsPrime {
			for j := i * 2; j <= n; j += i {
				sieve[j].IsPrime = false
			}
		}
	}
	result := sieve[n].IsPrime
	return result
}
