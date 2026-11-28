package server_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/string1225/remote-agent-cli/internal/agent"
)

func TestSharedImagePreviewUsesFileContentAndLeavesDownloadsUnchanged(t *testing.T) {
	f := setupAt(t, "/agents")
	f.s.Config.SharedFiles = t.TempDir()
	device, credential, _, _ := f.connectedDevice(f.user("image-sharer"))
	cfg := agent.Config{ID: device.ID, Credential: credential, Server: f.url}
	image := []byte("\x89PNG\r\n\x1a\nfixture")
	for _, example := range []struct {
		name string
		data []byte
		mime string
	}{{"picture.dat", image, "image/png"}, {"fake.png", []byte("<script>untrusted</script>"), ""}} {
		path := filepath.Join(t.TempDir(), example.name)
		if err := os.WriteFile(path, example.data, 0600); err != nil {
			t.Fatal(err)
		}
		file, err := agent.UploadFileWithOptions(context.Background(), cfg, path, agent.FileUploadOptions{Class: "sensitive", UserConfirmed: true})
		if err != nil {
			t.Fatal(err)
		}
		for _, request := range []struct{ method, query string }{{"HEAD", ""}, {"GET", ""}, {"GET", "?image=1"}} {
			req, err := http.NewRequest(request.method, file.URL+request.query, nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, readErr := io.ReadAll(resp.Body)
			resp.Body.Close()
			if readErr != nil {
				t.Fatal(readErr)
			}
			if request.query != "" && example.mime == "" {
				if resp.StatusCode != http.StatusUnsupportedMediaType {
					t.Fatal("non-image accepted", resp.StatusCode)
				}
				continue
			}
			mime, disposition := "application/octet-stream", "attachment;"
			if request.query != "" {
				mime, disposition = example.mime, "inline;"
			}
			if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != mime || !strings.HasPrefix(resp.Header.Get("Content-Disposition"), disposition) || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
				t.Fatal("unexpected response", request, resp.Status, resp.Header)
			}
			if request.method == "HEAD" {
				if resp.Header.Get("X-File-Preview-Type") != example.mime || len(body) != 0 {
					t.Fatal("incorrect preview metadata", resp.Header, body)
				}
			} else if !bytes.Equal(body, example.data) {
				t.Fatal("file bytes changed")
			}
		}
	}
}
