package gitauth

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const ghVersion = "2.106.0"
const maxGHArchive = 48 << 20

var ghChecksums = map[string]string{
	"windows_amd64.zip":  "d406f442ca0baa3d3e9c695e9cded1aa48e67dad3294b8947e5ab84f980b4844",
	"windows_arm64.zip":  "6099b15d88eb96b7955050e84bd002432f9572857402d7f342c87cfaeaa83082",
	"macOS_amd64.zip":    "f43a04a5ffe0717e2e39d7591cbc50db24c6c38d09d0ea4998be27cd197758e3",
	"macOS_arm64.zip":    "22b2b723dfbc69b6022b1b08604ff51c0db5aa8b6774b4ced1a47b8413a995d6",
	"linux_amd64.tar.gz": "a476449fa9625413c54a3734eded62e9e480e49f421ff08e7f3b3879c059a033",
	"linux_arm64.tar.gz": "5e8a0c51e1a8345f36bd0b8bb88604b6a5388df16f3ab3e3b9b6d794fa223a67",
}

func (g GH) releaseClient() (*http.Client, func(), error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	for _, entry := range g.Env {
		key, value, _ := strings.Cut(entry, "=")
		if strings.EqualFold(key, "HTTPS_PROXY") && value != "" {
			proxy, err := url.Parse(value)
			if err != nil {
				return nil, nil, err
			}
			transport.Proxy = http.ProxyURL(proxy)
		}
	}
	client := &http.Client{Transport: transport, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		switch req.URL.Host {
		case "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com":
			if req.URL.Scheme == "https" && len(via) < 5 {
				return nil
			}
		}
		return errors.New("unexpected GitHub release redirect")
	}}
	return client, transport.CloseIdleConnections, nil
}

func ghDownload(ctx context.Context, client *http.Client, address string, limit int64) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.ContentLength > limit {
		return nil, errors.New("GitHub release download failed")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if int64(len(data)) > limit {
		return nil, errors.New("GitHub release exceeds size limit")
	}
	return data, err
}

func ghAsset(platform, arch string) string {
	if arch != "amd64" && arch != "arm64" {
		return ""
	}
	switch platform {
	case "windows":
		return "gh_" + ghVersion + "_windows_" + arch + ".zip"
	case "darwin":
		return "gh_" + ghVersion + "_macOS_" + arch + ".zip"
	case "linux":
		return "gh_" + ghVersion + "_linux_" + arch + ".tar.gz"
	}
	return ""
}

func (g GH) Install(ctx context.Context) error {
	if _, err := g.Find(ctx); err == nil {
		return nil
	}
	asset := ghAsset(runtime.GOOS, runtime.GOARCH)
	if asset == "" {
		return ErrGHUnsupported
	}
	if err := g.install(ctx, asset); err != nil {
		return ErrGHInstall
	}
	return nil
}

func (g GH) install(ctx context.Context, asset string) error {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Minute)
	defer cancel()
	client, closeIdle, err := g.releaseClient()
	if err != nil {
		return err
	}
	defer closeIdle()
	release := url.URL{Scheme: "https", Host: "github.com", Path: "/cli/cli/releases/download/v" + ghVersion + "/"}
	archive, err := ghDownload(ctx, client, release.String()+asset, maxGHArchive)
	if err != nil {
		return err
	}
	if fmt.Sprintf("%x", sha256.Sum256(archive)) != ghChecksums[strings.TrimPrefix(asset, "gh_"+ghVersion+"_")] {
		return errors.New("GitHub release checksum mismatch")
	}
	return g.installArchive(ctx, asset, archive)
}

func (g GH) installArchive(ctx context.Context, asset string, archive []byte) error {
	target := g.Executable()
	dir, err := os.MkdirTemp(g.Root, ".gh-install-")
	if err != nil {
		return err
	}
	name := filepath.Base(target)
	staged := filepath.Join(dir, name)
	defer os.Remove(dir)
	defer os.Remove(staged)
	executable, err := os.OpenFile(staged, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		return err
	}
	err = errors.Join(extractGH(archive, asset, name, executable), executable.Close())
	if err != nil || !g.usable(ctx, staged) {
		return errors.New("invalid GitHub CLI executable")
	}
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return err
	}
	return os.Rename(staged, target)
}

func extractGH(archive []byte, asset, name string, dst io.Writer) error {
	if strings.HasSuffix(asset, ".zip") {
		reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
		if err != nil {
			return err
		}
		for _, entry := range reader.File {
			if path.Base(entry.Name) == name && entry.Mode().IsRegular() && entry.UncompressedSize64 <= maxGHArchive {
				file, err := entry.Open()
				if err != nil {
					return err
				}
				defer file.Close()
				return copyGH(dst, file)
			}
		}
	} else {
		reader, err := gzip.NewReader(bytes.NewReader(archive))
		if err != nil {
			return err
		}
		defer reader.Close()
		tape := tar.NewReader(io.LimitReader(reader, 2*maxGHArchive))
		for {
			entry, err := tape.Next()
			if err != nil {
				return err
			}
			if path.Base(entry.Name) == name && entry.FileInfo().Mode().IsRegular() && entry.Size <= maxGHArchive {
				return copyGH(dst, tape)
			}
		}
	}
	return errors.New("executable not found in GitHub release")
}

func copyGH(dst io.Writer, src io.Reader) error {
	count, err := io.Copy(dst, io.LimitReader(src, maxGHArchive+1))
	if count == 0 || count > maxGHArchive {
		return errors.New("unexpected GitHub CLI executable size")
	}
	return err
}
