package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Exercise the real installer with a private destination and a tiny release.
// Replace only the network transport, never consult the user's installation.
func TestInstaller(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("unsupported host")
	}
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("unsupported CPU")
	}
	root := t.TempDir()
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(name, data, 0700); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(root, "install dir")
	binName := "dcl"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	bin := filepath.Join(dir, binName)
	receipt := filepath.Join(dir, ".dcl-install.sha256")
	marker := filepath.Join(dir, "leave alone")
	zipFile := filepath.Join(root, "dcl.zip")
	var payload bytes.Buffer
	w := zip.NewWriter(&payload)
	path := "dcl-1.2.3/bin/" + runtime.GOOS + "-" + runtime.GOARCH + "/" + binName
	entry, err := w.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = entry.Write([]byte("version one")); err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	write(zipFile, payload.Bytes())
	checksum := []byte(fmt.Sprintf("%x  dcl-1.2.3.zip\n", sha256.Sum256(payload.Bytes())))
	write(zipFile+".sha256", checksum)
	t.Setenv("DCL_TEST_ZIP", zipFile)
	t.Setenv("DCL_TEST_DIR", dir)
	if runtime.GOOS != "windows" {
		if _, err := exec.LookPath("unzip"); err != nil {
			t.Skip("unzip unavailable")
		}
		write(filepath.Join(root, "curl"), []byte(`#!/bin/sh
while [ "$#" -gt 0 ]; do
    case "$1" in
        -o) shift; dest=$1 ;;
        https://github.com/Aero123421/dcl/releases/latest) printf '%s' https://github.com/Aero123421/dcl/releases/tag/v1.2.3; exit ;;
        https://github.com/Aero123421/dcl/releases/download/v1.2.3/dcl-1.2.3.zip.sha256) cp "$DCL_TEST_ZIP.sha256" "$dest"; exit ;;
        https://github.com/Aero123421/dcl/releases/download/v1.2.3/dcl-1.2.3.zip) cp "$DCL_TEST_ZIP" "$dest"; exit ;;
    esac
    shift
done
exit 1
`))
		t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	run := func(action string, success bool) {
		t.Helper()
		var cmd *exec.Cmd
		if runtime.GOOS == "windows" {
			cmd = exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", `
$ErrorActionPreference = 'Stop'
function Invoke-RestMethod { param($Uri) @{tag_name='v1.2.3'} }
function Invoke-WebRequest {
 param([switch]$UseBasicParsing,$Uri,$OutFile)
 $base='https://github.com/Aero123421/dcl/releases/download/v1.2.3/dcl-1.2.3.zip'
 if ($Uri -eq $base) { [IO.File]::Copy($env:DCL_TEST_ZIP,$OutFile) }
 elseif ($Uri -eq "$base.sha256") { [IO.File]::Copy("$env:DCL_TEST_ZIP.sha256",$OutFile) }
 else { throw 'Unexpected URL' }
}
& ([scriptblock]::Create((Get-Content -LiteralPath ./install.ps1 -Raw))) -InstallDir $env:DCL_TEST_DIR -Action `+action)
		} else {
			cmd = exec.Command("sh", "-s", "--", action, "--dir", dir)
			script, err := os.ReadFile("install.sh")
			if err != nil {
				t.Fatal(err)
			}
			cmd.Stdin = bytes.NewReader(script)
		}
		out, err := cmd.CombinedOutput()
		if (err == nil) != success {
			t.Fatalf("%s: %v %s", action, err, out)
		}
	}
	check := func(name, want string) {
		t.Helper()
		got, err := os.ReadFile(name)
		if err != nil || string(got) != want {
			t.Fatalf("wanted %s in %s, got %s (%v)", want, name, got, err)
		}
	}
	run("install", true)
	check(bin, "version one")
	write(marker, []byte("ok"))
	run("update", true)
	write(zipFile+".sha256", []byte(strings.Repeat("0", 64)+"  dcl-1.2.3.zip\n"))
	run("update", false)
	check(bin, "version one")
	write(bin, []byte("replacement"))
	run("uninstall", false)
	check(bin, "replacement")
	write(bin, []byte("version one"))
	run("uninstall", true)
	run("uninstall", true)
	for _, name := range []string{bin, receipt} {
		if _, err := os.Lstat(name); !os.IsNotExist(err) {
			t.Fatal(name, err)
		}
	}
	check(marker, "ok")
	write(zipFile+".sha256", checksum)
	write(bin, []byte("other"))
	run("install", false)
	run("uninstall", false)
	check(bin, "other")
}
