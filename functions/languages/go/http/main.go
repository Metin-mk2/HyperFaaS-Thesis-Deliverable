package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/3s-rg-codes/HyperFaaS/pkg/worker/functionRuntimeInterface"
	"github.com/3s-rg-codes/HyperFaaS/proto/common"
)

type DogResponse struct {
	Message string `json:"message"`
	Status  string `json:"status"`
}

func main() {
	f := functionRuntimeInterface.New(10)
	f.Ready(Handler)
}

func Handler(ctx context.Context, in *common.CallRequest) (*common.CallResponse, error) {
	resp, err := http.Get("https://dog.ceo/api/breeds/image/random")
	if err != nil {
		return nil, fmt.Errorf("failed http request: %v", err)
	}
	defer resp.Body.Close()

	var dog DogResponse
	if err := json.NewDecoder(resp.Body).Decode(&dog); err != nil {
		return nil, fmt.Errorf("error parsing response: %v", err)
	}

	return &common.CallResponse{
		Data: []byte(dog.Message),
	}, nil
}
