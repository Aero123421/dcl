package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/x/term"
)

// Only the explicit install command downloads anything. Never use an API
// client, token, draft, preset or configurable URL in this path.
const (
	layaLibraryBase     = "https://github.com/DaragonTech/LibLayaX/releases/download/v1.0.15/"
	layaWeightsBase     = "https://huggingface.co/convaiinnovations/laya/resolve/ed6524f5ce8961e6b8dbd25004fa9b8ac8e80ec5/multilingual/"
	layaAssetDir        = "laya-cpu-1.0.15"
	maxLayaLibraryBytes = 48 << 20
)

type modelAsset struct {
	file string
	size int64
	sha  string
}

type layaPackage struct {
	archive  modelAsset
	library  string
	assets   []modelAsset
	progress io.Writer
}

// Pinned GitHub release assets, including platform-specific library builds.
var layaArchives = map[string]modelAsset{
	"linux/amd64":   {"liblayax-linux-1.0.15-x86_64.zip", 21125818, "65ff793eed594e070e414b53df3f1b1cc66e9b7d277218e28ea716bb48ca033a"},
	"linux/arm64":   {"liblayax-linux-1.0.15-arm64.zip", 21142164, "24f8a96ddfe50f140ff497731b1cecef5fab57232ca2e1fdfe551c0cadb8c0d4"},
	"darwin/amd64":  {"liblayax-macos-1.0.15-x86_64-compat-sse42.zip", 14135162, "15f9c2cb5c9d48feb58231c0b32a2aee4d694ceea8d351cb2951365d45010c26"},
	"darwin/arm64":  {"liblayax-macos-1.0.15-arm64.zip", 14103780, "301c08ef7da012d7e8ffedd55d63a951b7acc2d1259cdac02489da59e7627056"},
	"windows/amd64": {"liblayax-windows-1.0.15-x86_64-compat-sse42.zip", 15269353, "0c036fcf057f9ec5b8ed6bf8ff4ae7dd0f0c8809fe5aed5dd297b640b5f83f37"},
	"windows/arm64": {"liblayax-windows-1.0.15-arm64.zip", 14805968, "d604cf5784205975f395c5578fffe86a43d2fe311974e4b6fb2b526b5b4a9821"},
}

var layaAssets = []modelAsset{
	{"rl_agent_config.json", 472, "25061739243b617ad88d1219ba6f8a9c86c5881ca28df024fa2d9b3b2fcc30c6"},
	{"encoder/config.json", 1938, "83f6916d13ef0f556ac461f28308dc2bffa7ebeadee8ec9e2db5812020ea5bb4"},
	{"tokenizer/tokenizer_config.json", 524, "6c6b2d8e3c84ce0e671c129cd6b374b235d6f9863042a5836358d00a89bbb5a1"},
	{"tokenizer/tokenizer.json", 34363188, "609d8f4c067cd3950f88594c5a802616cea245823836ef5848ee4fc40aab5b6f"},
	{"model.safetensors", 643835514, "9d628fd971b700382ac6f65920a86f149777b2e748e0c955fb3b19695aa8f204"},
}

var (
	errInstallNetwork   = fault("model_download", "model", "download failed, check HTTPS access to GitHub and Hugging Face or use dcl model add for offline registration")
	errInstallHash      = fault("model_integrity", "model", "downloaded file failed size or SHA-256 verification, no model registered")
	errInstallArchive   = fault("model_archive", "model", "expected CPU library missing or invalid, no model registered")
	errInstallDisk      = fault("model_storage", "model", "cannot store model files, check permissions and allow at least 1 GB free space")
	errInstallExists    = fault("model_assets_exist", "model", "local Laya files already exist, use dcl model add to register trusted files, see MODEL.md")
	errInstallCancelled = fault("model_cancelled", "model", "installation cancelled or timed out, no model registered")
)

func layaPlatform(goos, goarch string) (layaPackage, error) {
	archive, ok := layaArchives[goos+"/"+goarch]
	if !ok {
		return layaPackage{}, fault("model_platform", "model", "no Laya download for this platform, use dcl model add")
	}
	library := map[string]string{"linux": "liblaya.so", "windows": "laya.dll", "darwin": "liblaya.dylib"}[goos]
	return layaPackage{archive: archive, library: library, assets: layaAssets}, nil
}

func modelDownloadSite(u *url.URL) string {
	if u == nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" || u.Host != u.Hostname() || u.Fragment != "" {
		return ""
	}
	switch u.Host {
	case "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com":
		return "github"
	case "huggingface.co", "cdn-lfs.huggingface.co", "cdn-lfs.hf.co", "cdn-lfs-us-1.hf.co", "cas-bridge.xethub.hf.co", "us.aws.cdn.hf.co", "eu.aws.cdn.hf.co":
		return "hf"
	}
	return ""
}

func modelRedirect(req *http.Request, via []*http.Request) error {
	if len(via) == 0 || len(via) > 6 || modelDownloadSite(req.URL) == "" || modelDownloadSite(req.URL) != modelDownloadSite(via[0].URL) {
		return errInstallNetwork
	}
	req.Header.Del("Referer")
	return nil
}

func modelHTTPClient() *http.Client {
	tr := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		DisableCompression:  true,
		DialContext:         (&net.Dialer{Timeout: 20 * time.Second}).DialContext,
		TLSHandshakeTimeout: 20 * time.Second, ResponseHeaderTimeout: 90 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
	}
	return &http.Client{Transport: tr, CheckRedirect: modelRedirect}
}

// Copy exactly one fixed-size body to a private location. Never surface a
// signed redirect URL or server response body in diagnostics.
func downloadAsset(ctx context.Context, client *http.Client, base string, a modelAsset, dst io.Writer) error {
	if (base != layaLibraryBase && base != layaWeightsBase) || !fs.ValidPath(a.file) || a.size <= 0 || a.size > 1<<30 || !validDigest(a.sha) {
		return errInstallHash
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, base+a.file, nil)
	if e != nil || modelDownloadSite(req.URL) == "" {
		return errInstallNetwork
	}
	req.Header.Set("Accept-Encoding", "identity")
	res, e := client.Do(req)
	if e != nil {
		return errInstallNetwork
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return errInstallNetwork
	}
	if res.ContentLength >= 0 && res.ContentLength != a.size {
		return errInstallHash
	}
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(dst, h), io.LimitReader(res.Body, a.size+1))
	if e != nil {
		var fileErr *os.PathError
		if errors.As(e, &fileErr) || errors.Is(e, io.ErrShortWrite) {
			return errInstallDisk
		}
		return errInstallNetwork
	}
	if n != a.size || hex.EncodeToString(h.Sum(nil)) != a.sha {
		return errInstallHash
	}
	return nil
}

// The caller has authenticated the entire archive against the compiled
// manifest. Select exactly one CPU library; never use an archive member as a
// destination path and never unpack the other executables.
func extractLayaLibrary(data []byte, pkg layaPackage, w io.Writer) error {
	archive, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if e != nil || len(archive.File) > 512 {
		return errInstallArchive
	}
	prefix := strings.TrimSuffix(pkg.archive.file, ".zip") + "/"
	if pkg.archive.file == "liblayax-linux-1.0.15-x86_64.zip" {
		prefix += "compat-sse42/"
	}
	var member *zip.File
	for _, f := range archive.File {
		if f.Name != prefix+pkg.library {
			continue
		}
		if member != nil || !f.Mode().IsRegular() || f.UncompressedSize64 == 0 || f.UncompressedSize64 > maxLayaLibraryBytes {
			return errInstallArchive
		}
		member = f
	}
	if member == nil {
		return errInstallArchive
	}
	r, e := member.Open()
	if e != nil {
		return errInstallArchive
	}
	defer r.Close()
	n, e := io.Copy(w, io.LimitReader(r, int64(member.UncompressedSize64)+1))
	if e != nil || n != int64(member.UncompressedSize64) {
		return errInstallArchive
	}
	return nil
}

func writeModelAsset(root *os.Root, name string, fn func(io.Writer) error) error {
	f, e := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return errInstallDisk
	}
	e = fn(f)
	if e == nil && f.Sync() != nil {
		e = errInstallDisk
	}
	if closeErr := f.Close(); e == nil && closeErr != nil {
		e = errInstallDisk
	}
	return e
}

func installLaya(ctx context.Context, client *http.Client, pkg layaPackage) (localModel, error) {
	store, e := openModelStore(true)
	if e != nil {
		return localModel{}, e
	}
	defer store.Close()
	if _, e := store.Lstat("laya.json"); !errors.Is(e, os.ErrNotExist) {
		if e == nil {
			return localModel{}, errModelConflict
		}
		return localModel{}, errRegistry
	}
	if e = store.Mkdir(layaAssetDir, 0700); e != nil {
		if errors.Is(e, os.ErrExist) {
			return localModel{}, errInstallExists
		}
		return localModel{}, errInstallDisk
	}
	committed := false
	defer func() {
		if !committed {
			_ = store.RemoveAll(layaAssetDir)
		}
	}()
	dst, e := store.OpenRoot(layaAssetDir)
	if e != nil {
		return localModel{}, errInstallDisk
	}
	defer dst.Close()
	for _, dir := range []string{"multilingual", "multilingual/encoder", "multilingual/tokenizer"} {
		if dst.Mkdir(filepath.FromSlash(dir), 0700) != nil {
			return localModel{}, errInstallDisk
		}
	}
	if pkg.progress != nil {
		fmt.Fprintln(pkg.progress, "dcl  Laya  /  Downloading CPU library and model files (~700 MB)")
	}
	var archive bytes.Buffer
	if e = downloadAsset(ctx, client, layaLibraryBase, pkg.archive, &archive); e != nil {
		return localModel{}, e
	}
	if e = writeModelAsset(dst, pkg.library, func(w io.Writer) error { return extractLayaLibrary(archive.Bytes(), pkg, w) }); e != nil {
		return localModel{}, e
	}
	for _, asset := range pkg.assets {
		if ctx.Err() != nil {
			return localModel{}, errInstallCancelled
		}
		if asset.size > 1<<20 && pkg.progress != nil {
			fmt.Fprintf(pkg.progress, "dcl  Laya  /  %s  (%.1f MB)\n", asset.file, float64(asset.size)/1e6)
		}
		if !fs.ValidPath(asset.file) || strings.ContainsAny(asset.file, "\\:") {
			return localModel{}, errInstallHash
		}
		name := filepath.Join("multilingual", filepath.FromSlash(asset.file))
		if e = writeModelAsset(dst, name, func(w io.Writer) error { return downloadAsset(ctx, client, layaWeightsBase, asset, w) }); e != nil {
			return localModel{}, e
		}
	}
	if ctx.Err() != nil {
		return localModel{}, errInstallCancelled
	}
	if pkg.progress != nil {
		fmt.Fprintln(pkg.progress, "dcl  Laya  /  Verifying and registering files")
	}
	// Resolve the trusted configuration base, which may itself be an alias.
	// Publish only to the same directory handle we used to create this tree.
	installPath, e := filepath.EvalSymlinks(dst.Name())
	if e != nil {
		return localModel{}, errInstallDisk
	}
	m := localModel{Name: "laya", Runtime: "liblayax", Path: filepath.Join(installPath, "multilingual"), Library: filepath.Join(installPath, pkg.library)}
	m.Digest, e = hashLocalModel(m)
	if e != nil {
		return localModel{}, e
	}
	if ctx.Err() != nil {
		return localModel{}, errInstallCancelled
	}
	if e = publishModel(store, m); e != nil {
		return localModel{}, e
	}
	committed = true
	return m, nil
}

func installLayaCmd(machine bool) error {
	pkg, e := layaPlatform(runtime.GOOS, runtime.GOARCH)
	if e != nil {
		return e
	}
	if !machine && term.IsTerminal(os.Stderr.Fd()) && term.IsTerminal(os.Stdout.Fd()) {
		pkg.progress = os.Stderr
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	client := modelHTTPClient()
	defer client.CloseIdleConnections()
	m, e := installLaya(ctx, client, pkg)
	if e != nil {
		if ctx.Err() != nil {
			return errInstallCancelled
		}
		return e
	}
	return emit(modelSummary(m, "registered"))
}
