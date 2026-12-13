package main

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strings"
	"time"
)

// These commands report capabilities, not which credentials are installed.
var tuiProviderIDs = []string{"ollama", "openai", "google", "jev"}
var tuiOllamaModels = []string{"nimble", "clef", "clef-flash", "tev1"}

type tuiProvider struct {
	ID         string   `json:"id"`
	Default    string   `json:"default_model"`
	Endpoint   string   `json:"endpoint"`
	Transport  string   `json:"transport"`
	CloudOptIn bool     `json:"requires_allow_cloud"`
	Models     []string `json:"models,omitempty"`
}

func providersCmd(args []string) error {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		_, e := fmt.Fprintln(os.Stdout, "dcl providers [--json]   Show built-in adapters without contacting them.")
		return e
	}
	if len(args) > 1 || len(args) == 1 && args[0] != "--json" {
		return errors.New("usage: dcl providers [--json]")
	}
	providers := []tuiProvider{{ID: "local", Default: "builtin", Endpoint: "local", Transport: "direct", Models: localModelNames()}}
	for _, id := range tuiProviderIDs {
		info := tuiProvider{ID: id, Default: defaultModel(id), Endpoint: decisionEndpoint(id), Transport: "https", CloudOptIn: id != "ollama"}
		if id == "ollama" {
			info.Transport = "loopback"
			info.Models = tuiOllamaModels
		}
		providers = append(providers, info)
	}
	return emit(map[string]any{"providers": providers, "network_used": false})
}

type tuiOllamaStatus struct {
	State  string           `json:"state"`
	Models []tuiOllamaModel `json:"supported_installed"`
}
type tuiOllamaModel struct {
	Name   string `json:"name"`
	Digest string `json:"digest,omitempty"`
}

// Only read the local inventory on explicit request. No inference, redirects,
// proxy configuration, unbounded reads, unrelated names or raw server errors.
func tuiInspectOllama(transport http.RoundTripper) tuiOllamaStatus {
	status := tuiOllamaStatus{State: "unreachable", Models: []tuiOllamaModel{}}
	if transport == nil {
		transport = &http.Transport{Proxy: nil, DisableCompression: true, MaxResponseHeaderBytes: 16 << 10}
	}
	c := &http.Client{Timeout: 3 * time.Second, Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer c.CloseIdleConnections()
	res, err := c.Get("http://127.0.0.1:11434/api/tags")
	if err != nil {
		return status
	}
	defer res.Body.Close()
	status.State = "invalid_response"
	if res.StatusCode != http.StatusOK {
		return status
	}
	b, err := bounded(res.Body, 1<<20)
	if err != nil || !uniqueJSON(b) {
		return status
	}
	var inv struct {
		Models []struct{ Name, Model, Digest string }
	}
	if json.Unmarshal(b, &inv) != nil || inv.Models == nil {
		return status
	}
	seen := map[string]bool{}
	for _, m := range inv.Models {
		name := m.Name
		if name == "" {
			name = m.Model
		}
		name = strings.TrimSuffix(name, ":latest")
		if !providerModelOK("ollama", name) {
			continue
		}
		// Model pinning also calls this function. Never select one of two
		// competing records for the same model or trust contradictory aliases.
		if seen[name] || m.Model != "" && strings.TrimSuffix(m.Model, ":latest") != name {
			return tuiOllamaStatus{State: "invalid_response", Models: []tuiOllamaModel{}}
		}
		seen[name] = true
		model := tuiOllamaModel{Name: name}
		digest := strings.TrimPrefix(m.Digest, "sha256:")
		if len(digest) == 64 {
			if _, err := hex.DecodeString(digest); err == nil {
				model.Digest = strings.ToLower(digest)
			}
		}
		status.Models = append(status.Models, model)
	}
	status.State = "reachable"
	sort.Slice(status.Models, func(i, j int) bool { return status.Models[i].Name < status.Models[j].Name })
	return status
}
func doctorCmd(args []string) error {
	const usage = "dcl doctor [--json] [--local]   Only --local contacts the Ollama inventory on 127.0.0.1."
	local := false
	for _, arg := range args {
		switch arg {
		case "-h", "--help":
			_, e := fmt.Fprintln(os.Stdout, usage)
			return e
		case "--json":
		case "--local":
			local = true
		default:
			return errors.New(usage)
		}
	}
	presets, err := tuiPresets()
	var store string
	switch {
	case err != nil:
		store = "unavailable"
	case len(presets) > len(builtins):
		store = "available"
	default:
		store = "empty"
	}
	info := map[string]any{"cli": cliVersion, "engine": engineVersion, "os": runtime.GOOS, "arch": runtime.GOARCH,
		"local_models": localModelNames(), "preset_store": store, "builtins": len(builtins), "registered": len(presets) - len(builtins), "network_requested": local, "credentials_checked": false}
	if local {
		info["ollama"] = tuiInspectOllama(nil)
	}
	return emit(info)
}
