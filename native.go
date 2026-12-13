package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"github.com/ebitengine/purego"
	"os"
	"runtime"
	"strings"
	"unsafe"
)

// Only the short-lived worker touches a native model library. It reads the
// registered name and checks the file digest again before opening the DLL.
// A crash or unsolicited output is treated as a failed audit by the parent.
func nativeWorker(name, digest string) (exit int) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	reject := func(code string) int { fmt.Printf("{\"error\":%q}\n", code); return 2 }
	defer func() {
		if recover() != nil {
			exit = reject("dependency")
		}
	}()
	if !validLocalModelName(name) || !validDigest(digest) {
		return reject("invalid_request")
	}
	m, err := resolveLocalModel(name)
	if err != nil || m.Digest != digest || m.Runtime != "liblayax" || m.Python != "" {
		return reject("model_load")
	}
	lib, e := openNativeLibrary(m.Library)
	if e != nil {
		return reject("dependency")
	}
	// Do not unload a multithreaded native runtime in an active Go process.
	// OS teardown reclaims the DLL after the agent itself has been destroyed.
	var abi func() int32
	var create func(string, string) uintptr
	var predict func(uintptr, string) *byte
	var release func(*byte)
	var destroy func(uintptr)
	purego.RegisterLibFunc(&abi, lib, "laya_api_version")
	if abi() != 1 {
		return reject("dependency")
	}
	purego.RegisterLibFunc(&create, lib, "laya_create")
	purego.RegisterLibFunc(&predict, lib, "laya_predict")
	purego.RegisterLibFunc(&release, lib, "laya_free_string")
	purego.RegisterLibFunc(&destroy, lib, "laya_destroy")
	handle := create(m.Path, `{"backend":"cpu","threads":4,"allow_truncation":false}`)
	if handle == 0 {
		return reject("model_load")
	}
	defer destroy(handle)
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 65537), 65537)
	enc := json.NewEncoder(os.Stdout)
	for scanner.Scan() {
		r, _, e := encodeDecision("local", name, scanner.Bytes())
		if e != nil || len(r.Questions) > 8 {
			return reject("invalid_request")
		}
		payload, err := json.Marshal(struct {
			State     string              `json:"state"`
			Questions map[string]question `json:"questions"`
		}{r.State, r.Questions})
		if err != nil {
			return reject("invalid_request")
		}
		ptr := predict(handle, string(payload))
		if ptr == nil {
			return reject("inference")
		}
		b := copyNativeReply(ptr)
		release(ptr)
		var reply struct {
			Results []struct {
				Answers json.RawMessage `json:"answers"`
				Usage   json.RawMessage `json:"usage,omitempty"`
			} `json:"results"`
			Error string `json:"error"`
		}
		if len(b) == 0 || !uniqueJSON(b) || json.Unmarshal(b, &reply) != nil {
			return reject("invalid_response")
		}
		if reply.Error != "" {
			if strings.Contains(reply.Error, "exceeds") || strings.Contains(reply.Error, "context limit") {
				return reject("context_limit")
			}
			return reject("inference")
		}
		if len(reply.Results) != 1 || enc.Encode(reply.Results[0]) != nil {
			return reject("invalid_response")
		}
	}
	if scanner.Err() != nil {
		return 2
	}
	return 0
}

func copyNativeReply(p *byte) []byte {
	// v1 ABI returns owned NUL-terminated UTF-8. Never scan an unbounded string.
	for n := 0; n < 1<<20; n++ {
		if *(*byte)(unsafe.Add(unsafe.Pointer(p), n)) == 0 {
			return append([]byte(nil), unsafe.Slice(p, n)...)
		}
	}
	return nil
}
