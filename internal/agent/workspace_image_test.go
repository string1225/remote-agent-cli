package agent

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestWorkspaceImageOnlyReadsImagesUnderProject(t *testing.T) {
	dir := t.TempDir()
	workspace := filepath.Join(dir, "project")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	image := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{7}, attachmentChunkSize+3)...)
	inside := filepath.Join(workspace, "inside.png")
	outside := filepath.Join(dir, "outside.png")
	fake := filepath.Join(workspace, "not-a-picture.png")
	for path, data := range map[string][]byte{inside: image, outside: image, fake: []byte("<script>not an image</script>")} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	first, err := workspaceImage(workspace, inside, 0)
	if err != nil || first.MIME != "image/png" || first.Size != uint64(len(image)) || first.NextOffset != attachmentChunkSize {
		t.Fatalf("unexpected first chunk: %d %s %v", first.NextOffset, first.MIME, err)
	}
	last, err := workspaceImage(workspace, inside, first.NextOffset)
	if err != nil || last.NextOffset != first.Size || !bytes.Equal(append(first.Data, last.Data...), image) {
		t.Fatal("image chunks did not round trip", err)
	}
	denied := []string{outside, fake, "inside.png", workspace}
	link := filepath.Join(workspace, "outside-link.png")
	if os.Symlink(outside, link) == nil {
		denied = append(denied, link)
	}
	for _, path := range denied {
		if _, err := workspaceImage(workspace, path, 0); err == nil {
			t.Errorf("unexpectedly read %q", path)
		}
	}
}
