package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"
	"unicode/utf8"
)

const sessionGuide = `dcl session --offline --stdio [--model NAME | --policy FILE] [-p PRESET] [--all] [--text]
One JSON object per line: {"id":"draft-1","text":"The draft."}
Reply: {"id":"draft-1","exit":0,"report":{...}}. Use a string id (1-192 safe characters).
Exit in each reply is the draft status (0 pass, 1 revise, 2 incomplete).
Protocol, model or planning errors stop the session with exit 2 and an error on stderr.
Close stdin at EOF to release weights. 10 min idle timeout, 3 min per draft.
No cloud, Ollama, evidence, result caching or final gate in session mode.`

func sessionCmd(args []string) error {
	f := flag.NewFlagSet("session", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	offline := f.Bool("offline", false, "")
	stdio := f.Bool("stdio", false, "")
	model := f.String("model", "builtin", "")
	profile := f.String("profile", "", "")
	preset := f.String("p", "security-report", "")
	path := f.String("policy", "", "")
	all := f.Bool("all", false, "")
	show := f.Bool("text", false, "")
	if e := f.Parse(args); e == flag.ErrHelp {
		_, e = fmt.Fprintln(os.Stdout, sessionGuide)
		return e
	} else if e != nil || f.NArg() != 0 || !*offline || !*stdio {
		return errors.New(sessionGuide)
	}
	used := map[string]bool{}
	f.Visit(func(v *flag.Flag) { used[v.Name] = true })
	if used["profile"] && used["model"] || used["policy"] && (used["model"] || used["profile"] || used["p"] || *path == "") {
		return fault("policy_override", "policy", "choose a policy or local model and preset")
	}
	var p Policy
	var err error
	if *path != "" {
		p, err = getPolicy(*path)
	} else {
		if *preset == "-" {
			return errors.New("session stdin is reserved for JSON lines")
		}
		pr, e := loadPreset(*preset)
		if e != nil {
			return e
		}
		p = defaultPolicy(pr)
		p.Model = *model
		if used["profile"] {
			p.Model = *profile
		}
	}
	if err != nil {
		return err
	}
	if p.Provider != "local" || p.EvidenceHash != "" || *path != "" && p.Model != "builtin" && p.ModelDigest == "" {
		return fault("session_policy", "policy", "use a directly loaded local model, pinned in any policy, without external evidence")
	}
	if e := bindLocal(&p); e != nil {
		return e
	}
	if p.Model == "builtin" {
		if *path == "" {
			p.MaxQuestions = questionLimit
		}
		if e := builtinValidate(p, false); e != nil {
			return e
		}
	}
	if e := p.validate(); e != nil {
		return e
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return sessionLoop(ctx, p, os.Stdin, os.Stdout, *all, *show)
}

func sessionLoop(ctx context.Context, p Policy, in io.Reader, out io.Writer, all, show bool) (err error) {
	type line struct {
		data []byte
		err  error
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	input := make(chan line)
	// At most one line of read-ahead. Backpressure bounds queued draft memory.
	go func(readerCtx context.Context) {
		defer close(input)
		sc := bufio.NewScanner(in)
		sc.Buffer(make([]byte, 4096), 8<<20)
		for sc.Scan() {
			select {
			case input <- line{data: append([]byte(nil), sc.Bytes()...)}:
			case <-readerCtx.Done():
				return
			}
		}
		if sc.Err() != nil {
			select {
			case input <- line{err: errors.New("invalid or oversized input line")}:
			case <-readerCtx.Done():
			}
		}
	}(ctx)
	var closeFn func() error
	defer func() {
		if closeFn != nil {
			if e := closeFn(); err == nil {
				err = e
			}
		}
	}()
	enc := json.NewEncoder(out)
	for {
		var l line
		var ok bool
		select {
		case <-ctx.Done():
			return fault("cancelled", "session", "session cancelled")
		case <-time.After(10 * time.Minute):
			return fault("session_idle", "session", "session timed out waiting for a draft")
		case l, ok = <-input:
			if !ok {
				return nil
			}
		}
		var msg struct {
			ID   string `json:"id"`
			Text string `json:"text"`
		}
		if l.err != nil || !utf8.Valid(l.data) || !uniqueJSON(l.data) {
			return fault("session_input", "session", "expected one UTF-8 JSON object per line, up to 8 MiB")
		}
		if _, e := checkedFields(l.data, "id", "text"); !e || json.Unmarshal(l.data, &msg) != nil || !auditIdent.MatchString(msg.ID) || !safeDraft(msg.Text) {
			return fault("session_input", "session", "expected id and text, draft limit 1048576 bytes")
		}
		job, e := prepare(msg.Text, p, runOptions{})
		if e != nil {
			return e
		}
		if closeFn == nil {
			ctx, closeFn, e = withLocalSession(ctx, p)
			if e != nil {
				return e
			}
		}
		sub, stop := context.WithTimeout(ctx, 3*time.Minute)
		rep, e := live(sub, p, job)
		stop()
		if e != nil {
			return e
		}
		redact(&rep, all, show)
		code := 0
		if rep.Status == "revise" {
			code = 1
		} else if rep.Status != "pass" {
			code = 2
		}
		if enc.Encode(map[string]any{"id": msg.ID, "exit": code, "report": rep}) != nil {
			return fault("output", "session", "cannot write session result")
		}
	}
}
