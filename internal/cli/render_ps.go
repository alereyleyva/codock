package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
)

type psOutput struct {
	Environments []psEnvironmentOutput `json:"environments"`
}

type psEnvironmentOutput struct {
	Project            string                   `json:"project"`
	Environment        string                   `json:"environment"`
	ComposeProjectName string                   `json:"compose_project_name"`
	Status             domain.EnvironmentStatus `json:"status"`
	Services           []psServiceOutput        `json:"services"`
}

type psServiceOutput struct {
	Name      string               `json:"name"`
	Status    domain.ServiceStatus `json:"status"`
	Endpoints []psEndpointOutput   `json:"endpoints"`
}

type psEndpointOutput struct {
	Name    string                `json:"name"`
	Kind    domain.EndpointKind   `json:"kind"`
	Status  domain.EndpointStatus `json:"status"`
	Host    string                `json:"host"`
	Port    int                   `json:"port"`
	Scheme  string                `json:"scheme,omitempty"`
	Problem *domain.Problem       `json:"problem,omitempty"`
}

func renderPSJSON(writer io.Writer, listed daemon.EnvironmentListResponse, project, environment string) error {
	output := sortedPSOutput(listed, project, environment)
	return json.NewEncoder(writer).Encode(output)
}

func renderPSHuman(writer io.Writer, listed daemon.EnvironmentListResponse, project, environment string) {
	output := sortedPSOutput(listed, project, environment)
	rows := [][]string{{"PROJECT", "ENVIRONMENT", "SERVICE", "STATUS", "ENDPOINT"}}
	for _, environment := range output.Environments {
		for _, service := range environment.Services {
			for _, endpoint := range service.Endpoints {
				rows = append(rows, []string{environment.Project, environment.Environment, service.Name, string(endpoint.Status), psEndpointValue(endpoint)})
			}
		}
	}
	for _, environment := range output.Environments {
		for _, service := range environment.Services {
			for _, endpoint := range service.Endpoints {
				renderProblemHuman(writer, endpoint.Problem)
			}
		}
	}
	widths := make([]int, len(rows[0]))
	for _, row := range rows {
		for index, value := range row {
			if len(value) > widths[index] {
				widths[index] = len(value)
			}
		}
	}
	for _, row := range rows {
		for index, value := range row {
			_, _ = io.WriteString(writer, value)
			if index < len(row)-1 {
				_, _ = io.WriteString(writer, strings.Repeat(" ", widths[index]-len(value)+2))
			}
		}
		_, _ = io.WriteString(writer, "\n")
	}
}

func sortedPSOutput(listed daemon.EnvironmentListResponse, project, environment string) psOutput {
	output := psOutput{Environments: []psEnvironmentOutput{}}
	for _, candidate := range listed.Environments {
		if project != "" && candidate.Project != project || environment != "" && candidate.Environment != environment {
			continue
		}
		services := make([]psServiceOutput, 0, len(candidate.Services))
		for _, service := range candidate.Services {
			endpoints := make([]psEndpointOutput, 0, len(service.Endpoints))
			for _, endpoint := range service.Endpoints {
				endpoints = append(endpoints, psEndpointOutput{
					Name: endpoint.Name, Kind: endpoint.Kind, Status: endpoint.Status,
					Host: endpoint.Host, Port: endpoint.Port, Scheme: endpoint.Scheme, Problem: endpoint.Problem,
				})
			}
			sort.Slice(endpoints, func(left, right int) bool { return endpoints[left].Name < endpoints[right].Name })
			services = append(services, psServiceOutput{Name: service.Name, Status: service.Status, Endpoints: endpoints})
		}
		sort.Slice(services, func(left, right int) bool { return services[left].Name < services[right].Name })
		output.Environments = append(output.Environments, psEnvironmentOutput{
			Project: candidate.Project, Environment: candidate.Environment, ComposeProjectName: candidate.ComposeProjectName,
			Status: candidate.Status, Services: services,
		})
	}
	sort.Slice(output.Environments, func(left, right int) bool {
		if output.Environments[left].Project == output.Environments[right].Project {
			return output.Environments[left].Environment < output.Environments[right].Environment
		}
		return output.Environments[left].Project < output.Environments[right].Project
	})
	return output
}

func psEndpointValue(endpoint psEndpointOutput) string {
	if endpoint.Kind == "http" {
		return "http://" + endpoint.Host
	}
	return fmt.Sprintf("%s:%d", endpoint.Host, endpoint.Port)
}
