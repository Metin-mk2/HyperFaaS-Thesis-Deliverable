//go:build wasm || wasip1

package functionRuntimeInterface

import (
	"context"
	"unsafe"

	"github.com/3s-rg-codes/HyperFaaS/proto/common"
	"google.golang.org/protobuf/proto"
)

var (
	handlerFunc  func(context.Context, *common.CallRequest) (*common.CallResponse, error)
	instanceData = map[uint32][]byte{}
)

type Function struct{}

func New(timeout int) *Function { return &Function{} }

func (f *Function) Ready(handler func(context.Context, *common.CallRequest) (*common.CallResponse, error)) {
	handlerFunc = handler
}

// Inspired and adapted by:
//https://hackernoon.com/passing-and-returning-structured-datatypes-to-and-from-go-webassembly-module

//go:wasmexport allocate
func allocate(size uint32) uint32 {
	buf := make([]byte, size)
	ptr := uint32(uintptr(unsafe.Pointer(&buf[0])))
	instanceData[ptr] = buf
	return ptr
}

//go:wasmexport deallocate
func deallocate(ptr uint32, size uint32) {
	delete(instanceData, ptr)
}

// Info: The process function in Go does not strictly require the size parameter.
// If we were to read the data directly from the linear memory (as described in section 4.5.3) without a persisting reference,
// we would risk the Go GC freeing the memory prematurely.
// For this reason, we store the memory references in a global map to protect them from the GC.
// The size argument is included to maintain a consistent interface and is used by the Rust implementation.
//
//go:wasmexport process
func process(ptr uint32, size uint32) uint64 {

	// 4. read byte array from map inside WASM linear memory
	buf, ok := instanceData[ptr]
	//TODO: failure handling if allocation went wrong
	if !ok {
		return 0
	}

	// Unmarshal data into the corresponding Protocol Buffers structure
	var req common.CallRequest
	if err := proto.Unmarshal(buf, &req); err != nil {
		return returnError(err.Error())
	}

	// Execute handler
	resp, err := handlerFunc(context.Background(), &req)
	if err != nil {
		resp = &common.CallResponse{Error: &common.Error{Message: err.Error()}}
	} else if resp == nil {
		resp = &common.CallResponse{}
	}

	respBytes, err := proto.Marshal(resp)
	if err != nil {
		return returnError(err.Error())
	}

	// 5. allocates a second memory block to hold the
	//resulting response data and return pointer to it
	respPtr := allocate(uint32(len(respBytes)))
	copy(instanceData[respPtr], respBytes)

	return (uint64(respPtr) << 32) | uint64(len(respBytes))
}

func returnError(msg string) uint64 {
	resp := &common.CallResponse{Error: &common.Error{Message: msg}}
	respBytes, _ := proto.Marshal(resp)
	respPtr := allocate(uint32(len(respBytes)))
	copy(instanceData[respPtr], respBytes)
	return (uint64(respPtr) << 32) | uint64(len(respBytes))
}
