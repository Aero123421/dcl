package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

type draftInput struct {
	path   string
	data   []byte
	ranges []segRange
}

func gitBytes(args ...string) ([]byte, error) {
	c := exec.Command("git", args...)
	b, e := c.Output()
	if e != nil {
		return nil, fmt.Errorf("git %s failed, check repository and revision", args[0])
	}
	return b, nil
}

var hunk = regexp.MustCompile(`(?m)^@@ -[0-9]+(?:,[0-9]+)? \+([0-9]+)(?:,([0-9]+))? @@`)

func changedRanges(src string, patch []byte) []segRange {
	offsets := []int{0}
	for i, r := range src {
		if r == '\n' {
			offsets = append(offsets, i+1)
		}
	}
	offsets = append(offsets, len(src))
	var out []segRange
	for _, m := range hunk.FindAllSubmatch(patch, -1) {
		a, _ := strconv.Atoi(string(m[1]))
		a--
		n := 1
		if len(m[2]) != 0 {
			n, _ = strconv.Atoi(string(m[2]))
		}
		if n > 0 && a >= 0 && a+n < len(offsets) {
			out = append(out, segRange{offsets[a], offsets[a+n]})
		}
	}
	return out
}

func touches(b segRange, changes []segRange) bool {
	if changes == nil {
		return true
	}
	for _, c := range changes {
		if c.lo >= b.hi {
			return false
		}
		if c.hi > b.lo {
			return true
		}
	}
	return false
}

func draftCandidate(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".md", ".txt", ".markdown", ".mdx", ".rst", ".adoc", "":
		return !strings.HasPrefix(filepath.Base(name), ".")
	}
	return false
}

type ignoreCache map[string][]string

func (rules ignoreCache) ignoreMatch(path string) bool {
	dir := filepath.Dir(path)
	ignored := false
	var dirs []string
	for {
		dirs = append(dirs, dir)
		if filepath.Dir(dir) == dir {
			break
		}
		if _, e := os.Stat(filepath.Join(dir, ".git")); e == nil {
			break
		}
		dir = filepath.Dir(dir)
	}
	slices.Reverse(dirs)
	for _, base := range dirs {
		rel, _ := filepath.Rel(base, path)
		rel = filepath.ToSlash(rel)
		for _, file := range []string{".gitignore", ".dclignore"} {
			name := filepath.Join(base, file)
			lines, ok := rules[name]
			if !ok {
				if b, e := readPath(name, 1<<20); e == nil {
					lines = strings.Split(string(b), "\n")
				}
				rules[name] = lines
			}
			for _, rule := range lines {
				rule = strings.TrimSpace(rule)
				if rule == "" || strings.HasPrefix(rule, "#") {
					continue
				}
				negate := strings.HasPrefix(rule, "!")
				rule = strings.TrimPrefix(rule, "!")
				anchored := strings.HasPrefix(rule, "/")
				rule = strings.Trim(rule, "/")
				rule = strings.TrimPrefix(rule, "**/")
				parts := strings.Split(rel, "/")
				for j, part := range parts {
					target := part
					if anchored || strings.Contains(rule, "/") {
						target = strings.Join(parts[:j+1], "/")
					}
					if ok, _ := filepath.Match(filepath.FromSlash(rule), filepath.FromSlash(target)); ok {
						ignored = !negate
						break
					}
				}
			}
		}
	}
	return ignored
}

func collectDrafts(paths []string, v viewFlags) ([]draftInput, error) {
	var files []draftInput
	seen := map[string]bool{}
	rules := ignoreCache{}
	total := 0
	git := v.staged || v.changed || v.since != ""
	var diffArgs []string
	untracked := map[string]bool{}
	if git {
		if len(paths) > 0 || v.staged && v.changed || v.since != "" && (v.staged || v.changed) {
			return nil, fmt.Errorf("choose one Git selector without paths")
		}
		diffArgs = []string{"diff", "--no-ext-diff", "--no-textconv", "--relative", "--diff-filter=ACMR"}
		if v.staged {
			diffArgs = append(diffArgs, "--cached")
		} else {
			rev := "HEAD"
			if v.since != "" {
				rev = v.since
			}
			sha, e := gitBytes("rev-parse", "--verify", "--end-of-options", rev+"^{commit}")
			if e != nil {
				return nil, e
			}
			diffArgs = append(diffArgs, strings.TrimSpace(string(sha)))
		}
		raw, e := gitBytes(append(diffArgs, "--name-only", "-z", "--")...)
		if e != nil {
			return nil, e
		}
		if v.changed {
			b, e := gitBytes("ls-files", "-z", "--others", "--exclude-standard", "--", ".")
			if e != nil {
				return nil, e
			}
			for _, p := range strings.Split(string(b), "\x00") {
				untracked[p] = true
			}
			raw = append(raw, b...)
		}
		for _, p := range strings.Split(string(raw), "\x00") {
			if p != "" && draftCandidate(p) {
				paths = append(paths, p)
			}
		}
	}
	add := func(p string, auto bool) error {
		abs, _ := filepath.Abs(p)
		if seen[abs] || auto && (!draftCandidate(p) || rules.ignoreMatch(abs)) {
			return nil
		}
		seen[abs] = true
		var b []byte
		var e error
		if v.staged {
			b, e = gitBytes("show", ":./"+filepath.ToSlash(p))
		} else if p == "-" && !auto {
			b, e = bounded(os.Stdin, draftLimit)
		} else {
			if auto {
				st, err := os.Lstat(p)
				if err != nil {
					return err
				}
				if !st.Mode().IsRegular() || st.Mode()&0111 != 0 && filepath.Ext(p) == "" {
					return nil
				}
			}
			b, e = readPath(p, draftLimit)
		}
		if e != nil {
			return fmt.Errorf("%s: %w", p, e)
		}
		if len(b) > draftLimit {
			return fmt.Errorf("%s exceeds 1 MiB", p)
		}
		if !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
			return fmt.Errorf("expected UTF-8 text in %s", p)
		}
		if (auto || v.watch) && len(bytes.TrimSpace(b)) == 0 {
			return nil
		}
		f := draftInput{path: p, data: b}
		if git && !untracked[p] {
			patch, err := gitBytes(append(diffArgs, "--unified=0", "--", ":(literal)"+filepath.ToSlash(p))...)
			if err != nil {
				return err
			}
			f.ranges = changedRanges(string(b), patch)
			if len(f.ranges) == 0 {
				return nil
			}
		}
		total += len(b)
		if total > 64<<20 || len(files) >= 4096 {
			return fmt.Errorf("select at most 4096 files / 64 MiB")
		}
		files = append(files, f)
		return nil
	}
	for _, p := range paths {
		st, e := os.Stat(p)
		if !git && e == nil && st.IsDir() {
			e = filepath.WalkDir(p, func(n string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if d.IsDir() {
					if n != p && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" || d.Name() == "vendor") {
						return filepath.SkipDir
					}
					return nil
				}
				if !d.Type().IsRegular() {
					return nil
				}
				return add(n, true)
			})
		} else {
			if !git && p != "-" && os.IsNotExist(e) {
				return nil, missingInput(p)
			}
			e = add(p, git)
		}
		if e != nil {
			return nil, e
		}
	}
	if len(files) == 0 && !git && !v.watch {
		return nil, fmt.Errorf("no eligible text files")
	}
	return files, nil
}

func missingInput(name string) error {
	choices := strings.Fields(topCommands)
	if filepath.Base(name) != name {
		choices = nil
	}
	entries, _ := os.ReadDir(filepath.Dir(name))
	for _, d := range entries {
		choices = append(choices, filepath.Join(filepath.Dir(name), d.Name()))
	}
	best, match := 3, ""
	for _, s := range choices {
		if absDiff(len(name), len(s)) > 3 || len(s) > 300 {
			continue
		}
		a, b := []rune(name), []rune(s)
		row := make([]int, len(b)+1)
		for i := range row {
			row[i] = i
		}
		for i, x := range a {
			prev := row[0]
			row[0] = i + 1
			for j, y := range b {
				cost := 1
				if x == y {
					cost = 0
				}
				prev, row[j+1] = row[j+1], min(prev+cost, row[j]+1, row[j+1]+1)
			}
		}
		if row[len(b)] < best {
			best, match = row[len(b)], s
		}
	}
	if match != "" {
		return fmt.Errorf("unknown command or file %q. Did you mean %q?", name, match)
	}
	return fmt.Errorf("unknown command or file %q, see dcl help", name)
}

func absDiff(a, b int) int { return max(a-b, b-a) }
