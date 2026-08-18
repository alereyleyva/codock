package compose

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

type Command struct {
	Name string
	Args []string
	Dir  string
	Env  []string
}

type CommandResult struct {
	Stdout []byte
	Stderr []byte
}

type Executor interface {
	Run(context.Context, Command) (CommandResult, error)
}

type processExecutor struct{}

func (processExecutor) Run(ctx context.Context, command Command) (CommandResult, error) {
	process := exec.CommandContext(ctx, command.Name, command.Args...)
	process.Dir = command.Dir
	process.Env = command.Env
	var stdout, stderr bytes.Buffer
	process.Stdout = &stdout
	process.Stderr = &stderr
	err := process.Run()
	return CommandResult{Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}, err
}

type streamWriter struct {
	path string
	data []byte
	stop chan struct{}
	done chan error
}

func withGraphStreams(ctx context.Context, graph *ControlGraph, operation func(string, map[string]string) (CommandResult, error)) (CommandResult, error) {
	payloads := make(map[string][]byte, len(graph.Sources))
	for relativePath, source := range graph.Sources {
		payloads[relativePath] = source.Data
	}
	return withStreams(ctx, payloads, operation)
}

func withCanonicalStream(ctx context.Context, content []byte, operation func(string) (CommandResult, error)) (CommandResult, error) {
	return withStreams(ctx, map[string][]byte{"canonical.json": content}, func(root string, paths map[string]string) (CommandResult, error) {
		return operation(paths["canonical.json"])
	})
}

func withStreams(ctx context.Context, payloads map[string][]byte, operation func(string, map[string]string) (CommandResult, error)) (CommandResult, error) {
	root, err := os.MkdirTemp("", "codock-compose-")
	if err != nil {
		return CommandResult{}, fmt.Errorf("create private Compose namespace: %w", err)
	}
	if err := os.Chmod(root, 0o700); err != nil {
		_ = os.RemoveAll(root)
		return CommandResult{}, fmt.Errorf("secure private Compose namespace: %w", err)
	}
	defer os.RemoveAll(root)

	paths := make(map[string]string, len(payloads))
	writers := make([]streamWriter, 0, len(payloads))
	keys := make([]string, 0, len(payloads))
	for relativePath := range payloads {
		keys = append(keys, relativePath)
	}
	sort.Strings(keys)
	for _, relativePath := range keys {
		path := filepath.Join(root, relativePath)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return CommandResult{}, fmt.Errorf("create private Compose namespace directory: %w", err)
		}
		if err := syscall.Mkfifo(path, 0o600); err != nil {
			return CommandResult{}, fmt.Errorf("create private Compose stream: %w", err)
		}
		paths[relativePath] = path
		writer := streamWriter{path: path, data: payloads[relativePath], stop: make(chan struct{}), done: make(chan error, 1)}
		writers = append(writers, writer)
		go serveStream(ctx, writer)
	}

	result, operationErr := operation(root, paths)
	streamErr := stopStreamWriters(writers)
	return result, errors.Join(operationErr, streamErr)
}

func serveStream(ctx context.Context, writer streamWriter) {
	for {
		file, err := os.OpenFile(writer.path, os.O_WRONLY, 0o600)
		if err != nil {
			writer.done <- err
			return
		}
		select {
		case <-ctx.Done():
			_ = file.Close()
			writer.done <- ctx.Err()
			return
		case <-writer.stop:
			_ = file.Close()
			writer.done <- nil
			return
		default:
		}
		_, writeErr := file.Write(writer.data)
		closeErr := file.Close()
		if writeErr != nil || closeErr != nil {
			writer.done <- errors.Join(writeErr, closeErr)
			return
		}
		if err := waitForStreamReaderClose(ctx, writer); err != nil {
			writer.done <- err
			return
		}
	}
}

func waitForStreamReaderClose(ctx context.Context, writer streamWriter) error {
	for {
		descriptor, err := syscall.Open(writer.path, syscall.O_WRONLY|syscall.O_NONBLOCK, 0o600)
		if errors.Is(err, syscall.ENXIO) {
			return nil
		}
		if err != nil {
			return err
		}
		_ = syscall.Close(descriptor)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-writer.stop:
			return nil
		case <-time.After(time.Millisecond):
		}
	}
}

func stopStreamWriters(writers []streamWriter) error {
	for _, writer := range writers {
		close(writer.stop)
	}
	readers := make([]*os.File, 0, len(writers))
	for _, writer := range writers {
		reader, err := os.OpenFile(writer.path, os.O_RDONLY|syscall.O_NONBLOCK, 0o600)
		if err == nil {
			readers = append(readers, reader)
		}
	}
	defer func() {
		for _, reader := range readers {
			_ = reader.Close()
		}
	}()
	var streamErrors []error
	for _, writer := range writers {
		select {
		case err := <-writer.done:
			if err != nil && !errors.Is(err, context.Canceled) {
				streamErrors = append(streamErrors, err)
			}
		case <-time.After(5 * time.Second):
			streamErrors = append(streamErrors, fmt.Errorf("stream %q did not stop", filepath.Base(writer.path)))
		}
	}
	return errors.Join(streamErrors...)
}

func commandEnvironment(values map[string]string) []string {
	environment := make([]string, 0, len(os.Environ())+len(values)+1)
	for _, variable := range os.Environ() {
		name, _, _ := strings.Cut(variable, "=")
		if strings.HasPrefix(name, "COMPOSE_") {
			continue
		}
		if _, replaced := values[name]; !replaced {
			environment = append(environment, variable)
		}
	}
	environment = append(environment, "COMPOSE_DISABLE_ENV_FILE=1")
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		environment = append(environment, name+"="+values[name])
	}
	return environment
}
