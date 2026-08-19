package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
)

type upOutput struct {
	OperationID        string                    `json:"operation_id"`
	Project            string                    `json:"project"`
	Environment        string                    `json:"environment"`
	ComposeProjectName string                    `json:"compose_project_name"`
	Status             domain.EnvironmentStatus  `json:"status"`
	Endpoints          []daemon.EndpointResponse `json:"endpoints"`
	Problems           []*domain.Problem         `json:"problems"`
}

func renderUpJSON(writer io.Writer, operation daemon.OperationResponse) error {
	output := mappedUpOutput(operation)
	return json.NewEncoder(writer).Encode(output)
}

func renderUpHuman(writer io.Writer, operation daemon.OperationResponse) {
	output := mappedUpOutput(operation)
	_, _ = fmt.Fprintf(writer, "Environment %s/%s is %s\n", output.Project, output.Environment, output.Status)
	if len(output.Endpoints) > 0 {
		_, _ = fmt.Fprintln(writer, "\nSERVICE\tTYPE\tENDPOINT\tSTATUS")
		for _, endpoint := range output.Endpoints {
			address := fmt.Sprintf("%s:%d", endpoint.Host, endpoint.Port)
			if endpoint.Kind == domain.EndpointKindHTTP {
				address = "http://" + endpoint.Host
			}
			_, _ = fmt.Fprintf(writer, "%s\t%s\t%s\t%s\n", endpoint.Service, strings.ToUpper(string(endpoint.Kind)), address, endpoint.Status)
		}
	}
	if len(output.Problems) > 0 {
		_, _ = fmt.Fprintln(writer)
		for _, problem := range output.Problems {
			renderProblemHuman(writer, problem)
		}
	}
}

func mappedUpOutput(operation daemon.OperationResponse) upOutput {
	output := upOutput{
		OperationID: operation.ID, Project: operation.Project, Environment: operation.Environment,
		ComposeProjectName: operation.ComposeProjectName, Endpoints: []daemon.EndpointResponse{}, Problems: []*domain.Problem{},
	}
	if operation.Result != nil {
		output.Status = operation.Result.EnvironmentStatus
		output.Endpoints = operation.Result.Endpoints
		for _, endpoint := range operation.Result.Endpoints {
			if endpoint.Problem != nil {
				output.Problems = append(output.Problems, endpoint.Problem)
			}
		}
	}
	if operation.Problem != nil {
		output.Problems = append(output.Problems, operation.Problem)
	}
	return output
}
