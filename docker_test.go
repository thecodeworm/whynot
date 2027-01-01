package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDockerClue(t *testing.T) {
	const down, denied = "Docker is not running here, or", "this account may not use Docker"
	for output, want := range map[string]string{
		// Docker 29
		"Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?":                                                                                     down,
		"failed to connect to the docker API at unix:///run/none.sock; check if the path is correct and if the daemon is running: dial unix /run/none.sock: connect: no such file or directory": down,
		"permission denied while trying to connect to the docker API at unix:///var/run/docker.sock":                                                                                            denied,

		// Docker 27
		"docker: Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?.\nSee 'docker run --help'.":                                                                                            down,
		"Cannot connect to the Docker daemon at tcp://127.0.0.1:1. Is the docker daemon running?":                                                                                                                                         down,
		`permission denied while trying to connect to the Docker daemon socket at unix:///var/run/docker.sock: Get "http://%2Fvar%2Frun%2Fdocker.sock/v1.47/containers/json": dial unix /var/run/docker.sock: connect: permission denied`: denied,

		// Docker 20
		`Got permission denied while trying to connect to the Docker daemon socket at unix:///var/run/docker.sock: Get "http://%2Fvar%2Frun%2Fdocker.sock/v1.24/containers/json": dial unix /var/run/docker.sock: connect: permission denied`: denied,

		// About something else.
		"sh: ./docker.sh: Permission denied":                       "",
		"cat: /var/run/docker.sock: Permission denied":             "",
		"dial unix /run/other.sock: connect: permission denied":    "",
		"docker: Error response from daemon: No such image: nope.": "",
		"failed to connect to the docker API at tcp://nohost.invalid:2375: lookup nohost.invalid on 192.168.65.7:53: no such host": "",
	} {
		if got := errorClue(output); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%q: got %q, want %q", output, got, want)
		}
	}
}

func TestDockerClueSaysWhatToDo(t *testing.T) {
	for output, wants := range map[string][]string{
		"Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?": {"`DOCKER_HOST`", "Docker context"},
		"permission denied while trying to connect to the docker API at unix:///var/run/docker.sock":        {"`docker` group", "new login", "anything root can"},
	} {
		for _, want := range wants {
			if got := errorClue(output); !strings.Contains(got, want) {
				t.Errorf("%q: got %q, want it to mention %q", output, got, want)
			}
		}
	}
}

func TestDockerClueIsShown(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("log.txt", "permission denied while trying to connect to the docker API at unix:///var/run/docker.sock\n")
	if out, _ := b.whynot(side{}, "summary", "--exit", "1", "log.txt"); !strings.Contains(out, "**A clue, not proven:** this account may not use Docker") {
		t.Error(out)
	}
	needsUnix(t, "files with modes")
	// Any other "permission denied" keeps the clue it had.
	b.write("script.sh", "exit 0\n")
	if err := os.Chmod(filepath.Join(b.dir, "script.sh"), 0o644); err != nil {
		t.Fatal(err)
	}
	b.write("log.txt", "sh: ./script.sh: Permission denied\n")
	if out, _ := b.whynot(side{}, "summary", "--exit", "126", "log.txt"); !strings.Contains(out, "`./script.sh` may not be run as a program") {
		t.Error(out)
	}
}
