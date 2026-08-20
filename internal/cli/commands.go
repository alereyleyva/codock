package cli

import (
	"errors"
	"flag"
	"io"

	"github.com/alereyleyva/codock/internal/domain"
)

type UpCommand struct {
	Environment string
	JSON        bool
}

type DownCommand struct {
	Project       string
	Environment   string
	DeleteVolumes bool
	Forget        bool
	JSON          bool
}

type PSCommand struct {
	Project     string
	Environment string
	JSON        bool
}

type EndpointCommand struct {
	Name        string
	Environment string
	Format      string
}

type DoctorCommand struct {
	JSON bool
}

type SetupCommand struct {
	JSON bool
}

type UninstallCommand struct {
	JSON bool
}

func ParseUninstallCommand(args []string) (UninstallCommand, error) {
	flags := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	jsonOutput := flags.Bool("json", false, "write JSON output")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return UninstallCommand{}, errors.New("invalid uninstall arguments")
	}
	return UninstallCommand{JSON: *jsonOutput}, nil
}

func ParseSetupCommand(args []string) (SetupCommand, error) {
	flags := flag.NewFlagSet("setup", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	jsonOutput := flags.Bool("json", false, "write JSON output")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return SetupCommand{}, errors.New("invalid setup arguments")
	}
	return SetupCommand{JSON: *jsonOutput}, nil
}

func ParseUpCommand(args []string) (UpCommand, error) {
	flags := flag.NewFlagSet("up", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	environment := flags.String("env", domain.DefaultEnvironmentName, "environment name")
	jsonOutput := flags.Bool("json", false, "write JSON output")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return UpCommand{}, errors.New("invalid up arguments")
	}
	resolved, err := domain.ResolveEnvironmentName(*environment)
	if err != nil {
		return UpCommand{}, err
	}
	return UpCommand{Environment: resolved, JSON: *jsonOutput}, nil
}

func ParseDownCommand(args []string) (DownCommand, error) {
	flags := flag.NewFlagSet("down", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	project := flags.String("project", "", "tracked project")
	environment := flags.String("env", domain.DefaultEnvironmentName, "environment name")
	deleteVolumes := flags.Bool("volumes", false, "delete owned volumes")
	forget := flags.Bool("forget", false, "release retained identity")
	jsonOutput := flags.Bool("json", false, "write JSON output")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return DownCommand{}, errors.New("invalid down arguments")
	}
	resolved, err := domain.ResolveEnvironmentName(*environment)
	if err != nil {
		return DownCommand{}, err
	}
	if *project != "" {
		if _, err := domain.ComposeProjectName(*project, domain.DefaultEnvironmentName); err != nil {
			return DownCommand{}, err
		}
	}
	return DownCommand{Project: *project, Environment: resolved, DeleteVolumes: *deleteVolumes, Forget: *forget, JSON: *jsonOutput}, nil
}

func ParsePSCommand(args []string) (PSCommand, error) {
	flags := flag.NewFlagSet("ps", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	project := flags.String("project", "", "tracked project")
	environment := flags.String("env", "", "environment name")
	jsonOutput := flags.Bool("json", false, "write JSON output")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return PSCommand{}, errors.New("invalid ps arguments")
	}
	if *project != "" {
		if _, err := domain.ComposeProjectName(*project, domain.DefaultEnvironmentName); err != nil {
			return PSCommand{}, err
		}
	}
	if *environment != "" {
		resolved, err := domain.ResolveEnvironmentName(*environment)
		if err != nil {
			return PSCommand{}, err
		}
		*environment = resolved
	}
	return PSCommand{Project: *project, Environment: *environment, JSON: *jsonOutput}, nil
}

func ParseEndpointCommand(args []string) (EndpointCommand, error) {
	if len(args) == 0 {
		return EndpointCommand{}, errors.New("endpoint name is required")
	}
	name := args[0]
	if _, err := domain.ComposeProjectName(name, domain.DefaultEnvironmentName); err != nil {
		return EndpointCommand{}, errors.New("endpoint name must use slug syntax")
	}
	flags := flag.NewFlagSet("endpoint", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	environment := flags.String("env", domain.DefaultEnvironmentName, "environment name")
	format := flags.String("format", "address", "endpoint output format")
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 {
		return EndpointCommand{}, errors.New("invalid endpoint arguments")
	}
	resolved, err := domain.ResolveEnvironmentName(*environment)
	if err != nil {
		return EndpointCommand{}, err
	}
	if *format != "address" && *format != "url" && *format != "json" && *format != "env" {
		return EndpointCommand{}, errors.New("endpoint format is invalid")
	}
	return EndpointCommand{Name: name, Environment: resolved, Format: *format}, nil
}

func ParseDoctorCommand(args []string) (DoctorCommand, error) {
	flags := flag.NewFlagSet("doctor", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	jsonOutput := flags.Bool("json", false, "write JSON output")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return DoctorCommand{}, errors.New("invalid doctor arguments")
	}
	return DoctorCommand{JSON: *jsonOutput}, nil
}
