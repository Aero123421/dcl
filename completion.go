package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const reviewOpts = "--watch --confirm-files --changed --staged --since --resume --json --html --quiet --summary --progress --text --offline --local --allow-cloud --dry-run --suggest --preset --lang --no-config --input-per-million --output-per-million " + modelOptions

func completions(args []string) []string {
	prev := ""
	if len(args) > 0 {
		prev = args[len(args)-1]
	}
	switch prev {
	case "tui":
		return strings.Fields("--keys --policy --report --lang --simple --light")
	case "--model", "--profile":
		return append(localModelNames(), "nimble", "tev1", "clef", "clef-flash", "jev-latest", "gemini-decision-1", "gpt-6-luna")
	case "--provider":
		return []string{"local", "ollama", "openai", "google", "jev"}
	case "-p", "--preset":
		p, _ := tuiPresets()
		return p
	case "--lang":
		return []string{"ja", "en"}
	case "--format":
		return []string{"markdown", "plain", "txt"}
	case "--unit":
		return validUnits
	case "completion":
		return []string{"install", "uninstall", "bash", "zsh", "fish", "powershell"}
	case "install", "uninstall":
		if len(args) > 0 && args[0] == "completion" {
			return strings.Fields("bash zsh fish powershell")
		}
		if prev == "install" {
			return []string{"laya"}
		}
		return nil
	case "model":
		return strings.Fields("list inspect add install remove")
	case "preset":
		return strings.Fields("list show template validate ensure export add remove")
	case "--prompt-file", "--policy", "--report", "--evidence", "--reuse":
		return nil
	}
	if len(args) == 0 {
		return strings.Fields(topCommands + " " + reviewOpts)
	}
	if args[0] == "check" || args[0] == "gate" {
		return strings.Fields("--unit --all --text --model --provider --format --policy -p --evidence --offline --allow-cloud --local --json --expect-policy --dry-run")
	}
	return strings.Fields(reviewOpts)
}

const bashScript = `_dcl_complete() {
 local word
 COMPREPLY=()
 while IFS= read -r word; do
  [[ "$word" == "${COMP_WORDS[COMP_CWORD]}"* ]] && COMPREPLY+=("$word")
 done < <(command dcl __complete "${COMP_WORDS[@]:1:COMP_CWORD-1}")
 while IFS= read -r word; do
  COMPREPLY+=("$word")
 done < <(compgen -f -- "${COMP_WORDS[COMP_CWORD]}")
}
complete -o default -o filenames -F _dcl_complete dcl
`
const zshScript = `_dcl_complete() {
 local -a choices
 choices=("${(@f)$(command dcl __complete "${(@)words[2,CURRENT-1]}")}")
 _describe 'dcl' choices
 _files
}
(( $+functions[compdef] )) || { autoload -Uz compinit; compinit; }
compdef _dcl_complete dcl
`
const fishScript = `complete -c dcl -a '(command dcl __complete (commandline -opc)[2..-1])' -F
`
const psScript = `Register-ArgumentCompleter -Native -CommandName dcl -ScriptBlock {
 param($wordToComplete, $commandAst, $cursorPosition)
 $parts = @($commandAst.CommandElements | Select-Object -Skip 1 | ForEach-Object { $_.Extent.Text })
 if ($wordToComplete) { $parts = @($parts | Select-Object -First ($parts.Count - 1)) }
 dcl __complete @parts | Where-Object { $_.StartsWith($wordToComplete) }
 [System.Management.Automation.CompletionCompleters]::CompleteFilename($wordToComplete)
}
`

func completionCmd(args []string) error {
	mode := ""
	if len(args) > 0 && (args[0] == "install" || args[0] == "uninstall") {
		mode = args[0]
		args = args[1:]
	}
	shell := filepath.Base(os.Getenv("SHELL"))
	if shell == "." {
		shell = "bash"
	}
	if runtime.GOOS == "windows" {
		shell = "powershell"
	}
	if len(args) == 1 {
		shell = args[0]
	}
	scripts := map[string]string{"bash": bashScript, "zsh": zshScript, "fish": fishScript, "powershell": psScript}
	script := scripts[shell]
	if script == "" || len(args) > 1 {
		return errors.New("usage: dcl completion [install|uninstall] [bash|zsh|fish|powershell]")
	}
	if mode == "" {
		_, e := fmt.Print(script)
		return e
	}
	home, e := os.UserHomeDir()
	if e != nil {
		return e
	}
	path := filepath.Join(home, "."+shell+"rc")
	if shell == "zsh" && os.Getenv("ZDOTDIR") != "" {
		path = filepath.Join(os.Getenv("ZDOTDIR"), ".zshrc")
	}
	if shell == "fish" {
		dir := os.Getenv("XDG_CONFIG_HOME")
		if dir == "" {
			dir = filepath.Join(home, ".config")
		}
		path = filepath.Join(dir, "fish", "conf.d", "dcl.fish")
	}
	if shell == "powershell" {
		exe, e := exec.LookPath("pwsh")
		if e != nil {
			exe = "powershell.exe"
		}
		b, e := exec.Command(exe, "-NoProfile", "-NonInteractive", "-Command", "$PROFILE.CurrentUserAllHosts").Output()
		if e != nil {
			return e
		}
		path = strings.TrimSpace(string(b))
	}
	if !filepath.IsAbs(path) {
		return errors.New("expected absolute shell profile path")
	}
	st, e := os.Lstat(path)
	if e == nil && (!st.Mode().IsRegular() || st.Size() > 1<<20) {
		return errors.New("expected regular shell profile up to 1 MiB")
	}
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	const begin = "# >>> dcl completion >>>"
	const end = "# <<< dcl completion <<<"
	block := "\n" + begin + "\n" + script + end + "\n"
	data, e := os.ReadFile(path)
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	src := string(data)
	if strings.Contains(src, begin) || strings.Contains(src, end) {
		if strings.Count(src, begin) != 1 || !strings.Contains(src, block) {
			return errors.New("modified dcl block, check profile manually")
		}
		if mode == "install" {
			return nil
		}
		src = strings.Replace(src, block, "", 1)
	} else if mode == "uninstall" {
		return nil
	} else {
		src += block
	}
	if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".dcl-profile-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if st != nil {
		e = f.Chmod(st.Mode().Perm())
	}
	if e == nil {
		_, e = io.WriteString(f, src)
	}
	if err := f.Close(); err != nil {
		return err
	}
	if e != nil {
		return e
	}
	if e = os.Rename(f.Name(), path); e != nil {
		return e
	}
	fmt.Println("Updated", path, "— restart your shell")
	return nil
}
