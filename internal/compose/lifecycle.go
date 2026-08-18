package compose

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
)

type LifecycleRequest struct {
	Runtime          *RuntimeModel
	ProjectDirectory string
	ProjectName      string
	Profiles         []string
	DockerContext    string
	Environment      map[string]string
	Executor         Executor
	Wait             bool
}

func Up(ctx context.Context, request LifecycleRequest) (CommandResult, error) {
	arguments := []string{"up", "--detach"}
	if request.Wait {
		arguments = append(arguments, "--wait")
	}
	return runLifecycle(ctx, request, arguments...)
}

func Down(ctx context.Context, request LifecycleRequest, removeVolumes bool) (CommandResult, error) {
	arguments := []string{"down", "--remove-orphans"}
	if removeVolumes {
		arguments = append(arguments, "--volumes")
	}
	return runLifecycle(ctx, request, arguments...)
}

func runLifecycle(ctx context.Context, request LifecycleRequest, lifecycleArguments ...string) (CommandResult, error) {
	if request.Runtime == nil || request.Runtime.Model == nil || request.ProjectName == "" || !filepath.IsAbs(request.ProjectDirectory) {
		return CommandResult{}, errors.New("runtime model, absolute project directory, and project name are required")
	}
	if request.Runtime.graph != nil {
		if err := request.Runtime.graph.Verify(); err != nil {
			return CommandResult{}, err
		}
	}
	canonicalJSON, err := request.Runtime.Model.JSON()
	if err != nil {
		return CommandResult{}, err
	}
	defer clear(canonicalJSON)
	executor := request.Executor
	if executor == nil {
		executor = processExecutor{}
	}
	environment := make(map[string]string, len(request.Environment)+len(request.Runtime.Environment))
	for name, value := range request.Environment {
		environment[name] = value
	}
	for name, value := range request.Runtime.Environment {
		environment[name] = value
	}

	result, err := withCanonicalStream(ctx, canonicalJSON, func(path string) (CommandResult, error) {
		arguments := make([]string, 0)
		if request.DockerContext != "" {
			arguments = append(arguments, "--context", request.DockerContext)
		}
		arguments = append(arguments, "compose")
		arguments = append(arguments, "--project-directory", request.ProjectDirectory, "--project-name", request.ProjectName)
		for _, profile := range request.Profiles {
			arguments = append(arguments, "--profile", profile)
		}
		arguments = append(arguments, "--file", path)
		arguments = append(arguments, lifecycleArguments...)
		return executor.Run(ctx, Command{
			Name: "docker",
			Args: arguments,
			Dir:  request.ProjectDirectory,
			Env:  commandEnvironment(environment),
		})
	})
	if err != nil {
		return result, fmt.Errorf("Docker Compose lifecycle failed: %w", err)
	}
	return result, nil
}
