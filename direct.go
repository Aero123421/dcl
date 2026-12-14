package main

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

//go:embed runtimes/decide.py
var localHelper string

// Pin the registered identity before planning. Opening a runtime re-hashes
// the assets themselves. Merely listing models does not load any code.
func bindLocal(p *Policy) error {
	if p.Provider != "local" {
		return nil
	}
	d, e := localModelDigest(p.Model)
	if e != nil {
		return e
	}
	if p.ModelDigest != "" && p.ModelDigest != d {
		return fault("model_mismatch", "preflight", "registered model does not match the policy")
	}
	p.ModelDigest = d
	return nil
}

type sessionKey struct{}
type decisionSession struct {
	name, digest string
	cmd          *exec.Cmd
	input        io.WriteCloser
	output       *bufio.Reader
	abort        context.CancelFunc
}

// The model process receives no cloud credentials, proxy settings, shell
// initialization or model-hub token. Install trusted runtimes explicitly.
func runtimeEnv() []string {
	env := []string{"HF_HUB_OFFLINE=1", "HF_HUB_DISABLE_TELEMETRY=1", "HF_HUB_DISABLE_IMPLICIT_TOKEN=1", "TRANSFORMERS_OFFLINE=1", "TOKENIZERS_PARALLELISM=false", "PYTHONNOUSERSITE=1", "OMP_NUM_THREADS=4", "OPENBLAS_NUM_THREADS=1", "LANG=C.UTF-8"}
	for _, k := range []string{"HOME", "XDG_CONFIG_HOME", "TMPDIR", "TMP", "TEMP", "SystemRoot", "WINDIR", "LOCALAPPDATA", "APPDATA", "USERPROFILE", "ProgramFiles", "ProgramFiles(x86)", "ProgramData", "SYSTEMDRIVE"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

func withLocalSession(ctx context.Context, p Policy) (context.Context, func() error, error) {
	if p.Provider != "local" {
		return ctx, func() error { return nil }, nil
	}
	if err := bindLocal(&p); err != nil {
		return ctx, nil, err
	}
	if p.Model == "builtin" {
		return ctx, func() error { return nil }, nil
	}
	m, e := registeredLocalModel(p.Model)
	if e != nil {
		return ctx, nil, e
	}
	if m.Digest != p.ModelDigest {
		return ctx, nil, fault("model_mismatch", "preflight", "model changed during setup")
	}
	if ctx.Err() != nil {
		return ctx, nil, runtimeFailure("timeout")
	}
	child, abort := context.WithCancel(ctx)
	fail := func(e error) (context.Context, func() error, error) { abort(); return ctx, nil, e }
	var cmd *exec.Cmd
	if m.Runtime == "liblayax" && m.Python == "" {
		// Keep native library failures inside a disposable process. Only this
		// executable can be launched and it accepts registry names, never paths.
		exe, err := os.Executable()
		if err != nil {
			return fail(runtimeFailure("dependency"))
		}
		cmd = exec.CommandContext(child, exe, "__local_worker", m.Name, m.Digest)
	} else {
		m, e = resolveLocalModel(p.Model)
		if e != nil {
			return fail(e)
		}
		if m.Digest != p.ModelDigest || !filepath.IsAbs(m.Python) {
			return fail(runtimeFailure("model_load"))
		}
		args := []string{"-I", "-B", "-u", "-c", localHelper, "--runtime", m.Runtime, "--path", m.Path}
		if m.Library != "" {
			args = append(args, "--library", m.Library)
		}
		cmd = exec.CommandContext(child, m.Python, args...)
	}
	cmd.Env = runtimeEnv()
	cmd.Dir = filepath.Dir(cmd.Path)
	cmd.WaitDelay = 2 * time.Second
	in, e := cmd.StdinPipe()
	if e != nil {
		return fail(runtimeFailure("io"))
	}
	stdout, e := cmd.StdoutPipe()
	if e != nil {
		in.Close()
		return fail(runtimeFailure("io"))
	}
	if cmd.Start() != nil {
		in.Close()
		stdout.Close()
		return fail(runtimeFailure("dependency"))
	}
	w := &decisionSession{name: p.Model, digest: p.ModelDigest, cmd: cmd, input: in, output: bufio.NewReaderSize(stdout, 1<<20), abort: abort}
	return context.WithValue(ctx, sessionKey{}, w), w.close, nil
}

func (w *decisionSession) close() error {
	defer w.abort()
	_ = w.input.Close()
	// A native runtime that hangs during shutdown must never hang the CLI.
	timer := time.AfterFunc(5*time.Second, w.abort)
	defer timer.Stop()
	if w.cmd.Wait() != nil {
		return runtimeFailure("io")
	}
	return nil
}

func runtimeFailure(code string) error {
	switch code {
	case "dependency":
		return fault("runtime_dependency", "model", "cannot start the selected runtime; verify the interpreter, native library and architecture")
	case "model_load":
		return fault("model_load", "model", "model load or integrity check failed; run dcl model inspect NAME --verify")
	case "context_limit":
		return fault("context_limit", "model", "input exceeds model context; shorten the draft or use a preset with a smaller context")
	case "inference":
		return fault("model_inference", "model", "local inference failed; check available memory and model compatibility")
	case "timeout":
		return fault("model_timeout", "model", "local inference timed out or was cancelled")
	case "io":
		return fault("runtime_exit", "model", "local runtime stopped unexpectedly; check the installed runtime and memory")
	default:
		return fault("runtime_response", "model", "invalid, oversized or incomplete local response")
	}
}

func (w *decisionSession) decide(ctx context.Context, job batch) (map[string]float64, DecisionUsage, error) {
	var zero DecisionUsage
	if ctx.Err() != nil {
		return nil, zero, runtimeFailure("timeout")
	}
	stop := context.AfterFunc(ctx, w.abort)
	defer stop()
	var r request
	if json.Unmarshal(job.body, &r) != nil || r.Model != w.name {
		return nil, zero, runtimeFailure("invalid_request")
	}
	if _, err := w.input.Write(append(job.body, '\n')); err != nil {
		if ctx.Err() != nil {
			return nil, zero, runtimeFailure("timeout")
		}
		return nil, zero, runtimeFailure("io")
	}
	b, err := w.output.ReadSlice('\n')
	if ctx.Err() != nil {
		return nil, zero, runtimeFailure("timeout")
	}
	if err != nil {
		if errors.Is(err, bufio.ErrBufferFull) {
			w.abort()
			return nil, zero, runtimeFailure("response")
		}
		return nil, zero, runtimeFailure("io")
	}
	var status struct {
		Error string `json:"error"`
	}
	if !uniqueJSON(b) || json.Unmarshal(b, &status) != nil {
		return nil, zero, runtimeFailure("response")
	}
	if status.Error != "" {
		return nil, zero, runtimeFailure(status.Error)
	}
	ans, u, err := parseDecision("local", r, b)
	if err != nil {
		return nil, zero, runtimeFailure("response")
	}
	return ans, u, nil
}

// One running model serves all batches in order. No draft or hidden state is
// reused. Nothing is published until every result and the exit status pass.
func executeLocal(ctx context.Context, p Policy, out jobPlan) (Report, error) {
	start := time.Now()
	if err := bindLocal(&p); err != nil {
		return Report{}, err
	}
	r := out.report
	if r.ModelDigest != "" && p.ModelDigest != r.ModelDigest {
		return Report{}, runtimeFailure("model_load")
	}
	r.Mode = "local"
	r.ModelDigest = p.ModelDigest
	r.Usage = DecisionUsage{Model: p.Model}
	if ctx.Err() != nil {
		return Report{}, runtimeFailure("timeout")
	}
	if p.Model == "builtin" {
		if err := builtinJudge(out.src, p, &r); err != nil {
			return Report{}, err
		}
	} else if len(out.jobs) > 0 {
		w, _ := ctx.Value(sessionKey{}).(*decisionSession)
		var closeSession func() error
		if w == nil {
			c, closeFn, e := withLocalSession(ctx, p)
			if e != nil {
				return Report{}, e
			}
			w, _ = c.Value(sessionKey{}).(*decisionSession)
			closeSession = closeFn
			defer func() {
				if closeSession != nil {
					_ = closeSession()
				}
			}()
		}
		if w == nil || w.name != p.Model || w.digest != p.ModelDigest {
			return Report{}, runtimeFailure("model_load")
		}
		r.Usage.Known = true
		for _, job := range out.jobs {
			ans, u, e := w.decide(ctx, job)
			if e != nil {
				return Report{}, e
			}
			if u.InputTokens > math.MaxInt-r.Usage.InputTokens || u.OutputTokens > math.MaxInt-r.Usage.OutputTokens {
				return Report{}, runtimeFailure("response")
			}
			r.Usage.InputTokens += u.InputTokens
			r.Usage.OutputTokens += u.OutputTokens
			r.Usage.Known = r.Usage.Known && u.Known
			for id, at := range job.keys {
				v, ok := ans[id]
				if !ok {
					return Report{}, runtimeFailure("response")
				}
				r.Rows[at.row].Results[at.col].Probability = v
			}
		}
		if closeSession != nil {
			err := closeSession()
			closeSession = nil
			if err != nil {
				return Report{}, err
			}
		}
	}
	if ctx.Err() != nil {
		return Report{}, runtimeFailure("timeout")
	}
	summarize(&r)
	r.DurationMS = time.Since(start).Milliseconds()
	return r, nil
}

// Apply the same size and NUL constraints as a file-based check.
func safeDraft(s string) bool {
	return len(s) > 0 && len(s) <= draftLimit && !strings.ContainsRune(s, 0)
}
