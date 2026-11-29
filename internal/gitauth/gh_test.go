package gitauth

import (
	"archive/zip"
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGHReleaseAssetsHavePinnedDigests(t *testing.T) {
	for _, platform := range []string{"windows", "darwin", "linux"} {
		for _, arch := range []string{"amd64", "arm64"} {
			asset := ghAsset(platform, arch)
			if len(ghChecksums[strings.TrimPrefix(asset, "gh_"+ghVersion+"_")]) != 64 {
				t.Errorf("missing pinned digest for %s/%s", platform, arch)
			}
		}
	}
}

func TestGHExtractsOnlyTheRequestedBinary(t *testing.T) {
	var archive, output bytes.Buffer
	writer := zip.NewWriter(&archive)
	for name, content := range map[string]string{"LICENSE.txt": "unused", "bin/gh.exe": "fixture"} {
		file, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = file.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := extractGH(archive.Bytes(), "release.zip", "gh.exe", &output); err != nil || output.String() != "fixture" {
		t.Fatalf("unexpected extraction: %q, %v", output.String(), err)
	}
}

func TestGHHelperGitConfigEscapesManagedPath(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git is not installed")
	}
	gh := GH{Root: filepath.Join(t.TempDir(), "client's config")}
	command := exec.Command(git, "config", "--get", "credential.https://github.com.helper")
	command.Dir = t.TempDir()
	command.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+filepath.Join(command.Dir, "empty"), "GIT_CONFIG_PARAMETERS="+strings.TrimSpace(gh.HelperParameter()))
	output, err := command.CombinedOutput()
	if err != nil || !strings.Contains(string(output), "GH_CONFIG_DIR="+shellQuote(filepath.ToSlash(gh.Config()))) || !strings.Contains(string(output), shellQuote(filepath.ToSlash(gh.Executable()))) {
		t.Fatalf("Git rejected the managed helper: %s (%v)", output, err)
	}
}

func TestGHEnvironmentUsesClientConfigWithoutInjectedCredentials(t *testing.T) {
	gh := GH{Root: t.TempDir(), Env: []string{"GH_CONFIG_DIR=desktop", "gh_token=mock", "GITHUB_TOKEN=mock", "HTTPS_PROXY=fixture", "GH_FORCE_TTY=80"}}
	values := strings.Join(gh.environment(), "\n")
	if strings.Contains(values, "mock") || strings.Contains(values, "desktop") || strings.Contains(values, "GH_FORCE_TTY") || !strings.Contains(values, "GH_CONFIG_DIR="+filepath.Join(gh.Root, "gh-config")) || !strings.Contains(values, "HTTPS_PROXY=fixture") {
		t.Fatalf("isolated environment not applied: %s", values)
	}
}
