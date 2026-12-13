package main

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type modelInstallTransport func(*http.Request) (*http.Response, error)

func (rt modelInstallTransport) RoundTrip(r *http.Request) (*http.Response, error) { return rt(r) }

func modelArchiveFixture(t *testing.T, names ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, name := range names {
		writer, e := z.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = io.WriteString(writer, "fixture"); e != nil {
			t.Fatal(e)
		}
	}
	if e := z.Close(); e != nil {
		t.Fatal(e)
	}
	return b.Bytes()
}

func modelInstallFixture(t *testing.T) (layaPackage, map[string][]byte, *http.Client) {
	t.Helper()
	modelFixture(t)
	pkg := layaPackage{library: "liblaya.so"}
	data := map[string][]byte{}
	archive := modelArchiveFixture(t, "lib-1/liblaya.so", "lib-1/tools/some-binary")
	pkg.archive = modelAsset{"lib-1.zip", int64(len(archive)), hash(archive)}
	data[layaLibraryBase+pkg.archive.file] = archive
	for _, pin := range layaAssets {
		b := []byte("{}")
		pkg.assets = append(pkg.assets, modelAsset{pin.file, int64(len(b)), hash(b)})
		data[layaWeightsBase+pin.file] = b
	}
	rt := modelInstallTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.Body != nil || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("X-Goog-Api-Key") != "" {
			t.Fatal("unsafe request")
		}
		b, ok := data[r.URL.String()]
		if !ok {
			t.Fatal("unexpected URL")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b)), ContentLength: -1}, nil
	})
	return pkg, data, &http.Client{Transport: rt, CheckRedirect: modelRedirect}
}

func TestModelInstallPackages(t *testing.T) {
	for key, pin := range layaArchives {
		platform, arch, _ := strings.Cut(key, "/")
		p, e := layaPlatform(platform, arch)
		if e != nil || !validDigest(pin.sha) || pin.size <= 0 || pin.size > 25<<20 || p.library == "" {
			t.Fatal("bad platform", key)
		}
		dir := strings.TrimSuffix(pin.file, ".zip")
		if key == "linux/amd64" {
			dir += "/compat-sse42"
		}
		want := dir + "/" + p.library
		var dst bytes.Buffer
		if e = extractLayaLibrary(modelArchiveFixture(t, want, "other/"+p.library), p, &dst); e != nil || dst.String() != "fixture" {
			t.Fatal("CPU library", e)
		}
		for _, z := range [][]byte{modelArchiveFixture(t, want, want), modelArchiveFixture(t, "else/"+p.library), modelArchiveFixture(t, "../../"+p.library), []byte("not ZIP")} {
			if e = extractLayaLibrary(z, p, io.Discard); e == nil {
				t.Fatal("invalid archive accepted")
			}
		}
	}
	if len(layaArchives) != 6 || len(layaAssets) != 5 {
		t.Fatal("incomplete manifest")
	}
	if _, e := layaPlatform("other", "arm64"); e == nil {
		t.Fatal("accepted unsupported platform")
	}
	for _, pin := range layaAssets {
		if !validDigest(pin.sha) || pin.size <= 0 || pin.size > 1<<30 {
			t.Fatal("invalid asset")
		}
	}
}

func TestModelInstallAndRetainFiles(t *testing.T) {
	pkg, _, client := modelInstallFixture(t)
	t.Setenv("DCL_OPENAI_API_KEY", "placeholder")
	installed, e := installLaya(t.Context(), client, pkg)
	if e != nil {
		t.Fatal(e)
	}
	if installed.Runtime != "liblayax" || installed.Name != "laya" || installed.Python != "" || !filepath.IsAbs(installed.Library) {
		t.Fatal("incorrect adapter")
	}
	if _, e = resolveLocalModel("laya"); e != nil {
		t.Fatal(e)
	}
	if _, e = installLaya(t.Context(), client, pkg); !errors.Is(e, errModelConflict) {
		t.Fatal("overwrote registration", e)
	}
	if e = removeModel("laya"); e != nil {
		t.Fatal(e)
	}
	if _, e = installLaya(t.Context(), client, pkg); !errors.Is(e, errInstallExists) {
		t.Fatal("overwrote files", e)
	}
	if b, e := os.ReadFile(installed.Library); e != nil || string(b) != "fixture" {
		t.Fatal("file lost", e)
	}
	if _, e := os.Stat(filepath.Join(filepath.Dir(installed.Library), "tools")); !os.IsNotExist(e) {
		t.Fatal("extracted tool")
	}
}

func TestModelInstallNoPartialData(t *testing.T) {
	for _, kind := range []string{"hash", "header", "oversize", "archive", "network", "cancel"} {
		t.Run(kind, func(t *testing.T) {
			pkg, data, client := modelInstallFixture(t)
			key := layaWeightsBase + "model.safetensors"
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			expected := errInstallHash
			switch kind {
			case "hash":
				data[key] = []byte("[]")
			case "oversize":
				data[key] = []byte("{}12345")
			case "header":
				client.Transport = modelInstallTransport(func(r *http.Request) (*http.Response, error) {
					return &http.Response{StatusCode: 200, ContentLength: 1, Body: io.NopCloser(strings.NewReader("x"))}, nil
				})
			case "archive":
				data[layaLibraryBase+pkg.archive.file][0] ^= 1
			case "network":
				expected = errInstallNetwork
				client.Transport = modelInstallTransport(func(r *http.Request) (*http.Response, error) { return nil, errors.New("private server message") })
			case "cancel":
				cancel()
				expected = errInstallCancelled
			}
			if _, e := installLaya(ctx, client, pkg); !errors.Is(e, expected) {
				t.Fatal(e)
			}
			if _, e := registeredLocalModel("laya"); !errors.Is(e, errModelMissing) {
				t.Fatal("published incomplete model")
			}
			store, e := openModelStore(false)
			if e != nil {
				t.Fatal(e)
			}
			defer store.Close()
			if _, e = store.Lstat(layaAssetDir); !os.IsNotExist(e) {
				t.Fatal("partial assets remain")
			}
		})
	}
}

func TestModelInstallRedirectLimits(t *testing.T) {
	req := func(u string) *http.Request {
		r, e := http.NewRequest("GET", u, nil)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	start := req(layaWeightsBase + "file")
	allowed := req("https://us.aws.cdn.hf.co/signed")
	allowed.Header.Set("Referer", "private")
	if e := modelRedirect(allowed, []*http.Request{start}); e != nil || allowed.Header.Get("Referer") != "" {
		t.Fatal(e)
	}
	if e := modelRedirect(req("https://release-assets.githubusercontent.com/archive"), []*http.Request{req(layaLibraryBase + "archive")}); e != nil {
		t.Fatal(e)
	}
	for _, u := range []string{"http://huggingface.co/file", "https://huggingface.co.example.org", "https://127.0.0.1/file", "https://huggingface.co:8443/file", "https://user@huggingface.co/file", "https://github.com/file"} {
		if e := modelRedirect(req(u), []*http.Request{start}); e == nil {
			t.Fatal("redirect accepted")
		}
	}
	if e := modelRedirect(allowed, []*http.Request{start, start, start, start, start, start, start}); e == nil {
		t.Fatal("too many redirects")
	}
	for _, args := range [][]string{{"install", "other"}, {"install", "laya", "--url", "x"}, {"install"}} {
		if modelCmd(args) == nil {
			t.Fatal("invalid install request accepted")
		}
	}
}

func TestModelInstallConfigBaseAlias(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("XDG_CONFIG_HOME example")
	}
	pkg, _, client := modelInstallFixture(t)
	base := os.Getenv("XDG_CONFIG_HOME")
	alias := filepath.Join(t.TempDir(), "cfg")
	if e := os.Symlink(base, alias); e != nil {
		t.Fatal(e)
	}
	t.Setenv("XDG_CONFIG_HOME", alias)
	progress := &bytes.Buffer{}
	pkg.progress = progress
	got, e := installLaya(t.Context(), client, pkg)
	if e != nil {
		t.Fatal(e)
	}
	if !strings.HasPrefix(got.Path, base+string(filepath.Separator)) || progress.Len() == 0 {
		t.Fatal("alias not resolved")
	}
	if _, e := resolveLocalModel("laya"); e != nil {
		t.Fatal(e)
	}
}
