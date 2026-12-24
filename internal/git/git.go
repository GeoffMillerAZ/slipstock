// Package git runs the git command in a way that does not depend on where slipstock was started.
package git

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// Failure is a git command that did not succeed.
type Failure struct {
	Args   []string
	Code   int
	Stderr string
}

func (f *Failure) Error() string {
	text := strings.TrimSpace(f.Stderr)
	if text == "" {
		text = fmt.Sprintf("exit code %d", f.Code)
	}
	return fmt.Sprintf("git %s: %s", f.Args[0], text)
}

// Run runs git in dir and returns its standard output.
func Run(dir string, stdin []byte, args ...string) ([]byte, error) {
	return run(dir, stdin, false, args)
}

// Plain runs git without the person's own configuration, for commands whose output slipstock depends on.
func Plain(dir string, stdin []byte, args ...string) ([]byte, error) {
	return run(dir, stdin, true, args)
}

func run(dir string, stdin []byte, plain bool, args []string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.Env = environment(plain)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return stdout.Bytes(), &Failure{Args: args, Code: exit.ExitCode(), Stderr: stderr.String()}
	}
	if errors.Is(err, exec.ErrNotFound) {
		return nil, errors.New("slipstock needs the git command, which is not on the PATH")
	}
	return stdout.Bytes(), err
}

// environment drops the variables that git sets for its hooks. With them, a command meant for a kit would
// read the repository whose hook started slipstock.
func environment(plain bool) []string {
	env := []string{}
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		switch name {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES",
			"GIT_COMMON_DIR", "GIT_PREFIX", "GIT_NAMESPACE", "GIT_EXTERNAL_DIFF", "GIT_DIFF_OPTS":
			continue
		}
		env = append(env, entry)
	}
	env = append(env, "LC_ALL=C", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_REPLACE_OBJECTS=1")
	if plain {
		env = append(env, "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	}
	return env
}

// Blobs reads the content of objects by their hashes in one git process.
func Blobs(dir string, oids []string) (map[string][]byte, error) {
	if len(oids) == 0 {
		return map[string][]byte{}, nil
	}
	out, err := Run(dir, []byte(strings.Join(oids, "\n")+"\n"), "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	blobs := make(map[string][]byte, len(oids))
	reader := bufio.NewReader(bytes.NewReader(out))
	for _, oid := range oids {
		header, err := reader.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("git cat-file ended early: %w", err)
		}
		fields := strings.Fields(header)
		if len(fields) != 3 || fields[0] != oid || fields[1] != "blob" {
			return nil, fmt.Errorf("the repository in %s cannot read object %s: %s", dir, oid, strings.TrimSpace(header))
		}
		size, err := strconv.Atoi(fields[2])
		if err != nil {
			return nil, err
		}
		data := make([]byte, size)
		if _, err := io.ReadFull(reader, data); err != nil {
			return nil, err
		}
		if _, err := reader.Discard(1); err != nil {
			return nil, err
		}
		blobs[oid] = data
	}
	return blobs, nil
}
