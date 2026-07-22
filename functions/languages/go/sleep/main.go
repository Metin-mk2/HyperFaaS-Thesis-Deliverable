package main

import (
	"context"
	"time"

	"github.com/3s-rg-codes/HyperFaaS/pkg/worker/functionRuntimeInterface"
	"github.com/3s-rg-codes/HyperFaaS/proto/common"
)

func main() {
	f := functionRuntimeInterface.New(10)

	f.Ready(Handler)
}

func Handler(ctx context.Context, in *common.CallRequest) (*common.CallResponse, error) {
	time.Sleep(5 * time.Second)

	resp := &common.CallResponse{
		Data:  []byte("Finished Sleeping"),
		Error: nil,
	}

	return resp, nil
}
