package main

import (
	"bufio"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"time"
)

type reviewState struct {
	cache                 map[string]float64
	file                  *os.File
	reused                int
	total, done           int
	progress              bool
	start, last           time.Time
	inRate, outRate, cost float64
	priced                bool
}

func reviewDir() (string, error) {
	root, e := os.UserCacheDir()
	if e != nil {
		return "", e
	}
	wd, e := os.Getwd()
	if e != nil {
		return "", e
	}
	return filepath.Join(root, "dcl", "scan", hash([]byte(wd))), nil
}

func checkpoint(resume bool, s *reviewState) error {
	dir, e := reviewDir()
	if e != nil {
		return e
	}
	if e = os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	name := filepath.Join(dir, "scores")
	if resume {
		if f, err := os.Open(name); err == nil {
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				var k string
				var val float64
				if _, err := fmt.Sscan(sc.Text(), &k, &val); err == nil && validDigest(k) && val >= 0 && val <= 1 {
					s.cache[k] = val
				}
			}
			f.Close()
		}
	} else {
		if e = os.Truncate(name, 0); e != nil && !os.IsNotExist(e) {
			return e
		}
	}
	s.file, e = os.OpenFile(name, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	return e
}

func (s *reviewState) tick(force bool) {
	if s == nil || !s.progress || (!force && time.Since(s.last) < 150*time.Millisecond) {
		return
	}
	s.last = time.Now()
	eta := "…"
	if s.done > 0 {
		eta = (time.Duration(float64(time.Since(s.start)) * float64(max(0, s.total-s.done)) / float64(s.done))).Round(time.Second).String()
	}
	fmt.Fprintf(os.Stderr, "\r%d / %d   %v   ETA %-8s", s.done, s.total, time.Since(s.start).Round(time.Second), eta)
	if s.priced {
		fmt.Fprintf(os.Stderr, "  ~$%.6f", s.cost)
	}
	if force {
		fmt.Fprintln(os.Stderr)
	}
}

func (s *reviewState) usage(u DecisionUsage) {
	if s == nil {
		return
	}
	if !u.Known {
		s.priced = false
		return
	}
	s.cost += (float64(u.InputTokens)*s.inRate + float64(u.OutputTokens)*s.outRate) / 1e6
}

func cachedScore(o scanOptions, body []byte) (string, float64, bool) {
	if o.state == nil {
		return "", 0, false
	}
	key := hash([]byte(cliVersion + "\x00" + o.provider + "\x00" + o.digest + "\x00" + string(body)))
	val, ok := o.state.cache[key]
	return key, val, ok
}

func (s *reviewState) remember(key string, val float64) error {
	if s == nil || math.IsNaN(val) {
		return nil
	}
	s.cache[key] = val
	if s.file != nil {
		_, e := fmt.Fprintln(s.file, key, val)
		return e
	}
	return nil
}
