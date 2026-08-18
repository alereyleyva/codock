package daemon

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/logging"
	"github.com/alereyleyva/codock/internal/state"
)

type EnvironmentQueries interface {
	ListEnvironments(context.Context, string, string) (EnvironmentListResponse, error)
	Endpoint(context.Context, string, string) (EndpointResponse, error)
}

func registerQueryRoutes(router *http.ServeMux, operations EnvironmentOperations) {
	router.HandleFunc("GET /v1/environments", func(response http.ResponseWriter, request *http.Request) {
		queries, ok := operations.(EnvironmentQueries)
		if !ok {
			writeProblem(response, http.StatusServiceUnavailable, unavailableOperationsProblem())
			return
		}
		project, environment, err := queryFilters(request.URL.Query())
		if err != nil {
			writeProblem(response, http.StatusBadRequest, invalidQueryProblem())
			return
		}
		listed, err := queries.ListEnvironments(request.Context(), project, environment)
		if err != nil {
			writeOperationError(response, err)
			return
		}
		writeJSON(response, http.StatusOK, listed)
	})
	router.HandleFunc("GET /v1/environments/{environment_id}/endpoints/{endpoint_name}", func(response http.ResponseWriter, request *http.Request) {
		queries, ok := operations.(EnvironmentQueries)
		if !ok {
			writeProblem(response, http.StatusServiceUnavailable, unavailableOperationsProblem())
			return
		}
		environmentID := request.PathValue("environment_id")
		endpointName := request.PathValue("endpoint_name")
		if strings.TrimSpace(environmentID) == "" || strings.Contains(environmentID, "/") || !environmentNamePattern.MatchString(endpointName) {
			writeProblem(response, http.StatusBadRequest, invalidQueryProblem())
			return
		}
		endpoint, err := queries.Endpoint(request.Context(), environmentID, endpointName)
		if err != nil {
			writeOperationError(response, err)
			return
		}
		writeJSON(response, http.StatusOK, endpoint)
	})
}

func queryFilters(values url.Values) (string, string, error) {
	for key, entries := range values {
		if (key != "project" && key != "environment") || len(entries) != 1 {
			return "", "", errors.New("invalid environment query")
		}
	}
	project := values.Get("project")
	environment := values.Get("environment")
	if entries, exists := values["project"]; exists && (len(entries) != 1 || !environmentNamePattern.MatchString(project)) {
		return "", "", errors.New("invalid project filter")
	}
	if entries, exists := values["environment"]; exists && (len(entries) != 1 || !environmentNamePattern.MatchString(environment)) {
		return "", "", errors.New("invalid environment filter")
	}
	return project, environment, nil
}

func (service *OperationService) ListEnvironments(ctx context.Context, project, environment string) (EnvironmentListResponse, error) {
	models, err := service.store.ListEnvironmentReadModels(ctx, project, environment)
	if err != nil {
		return EnvironmentListResponse{}, err
	}
	response := EnvironmentListResponse{Environments: make([]EnvironmentResponse, 0, len(models))}
	for _, model := range models {
		mapped := EnvironmentResponse{
			ID: string(model.ID), Project: model.Project, Environment: model.Environment,
			ComposeProjectName: model.ComposeProjectName, Status: model.Status,
			Services: make([]ServiceResponse, 0, len(model.Services)),
		}
		for _, service := range model.Services {
			mappedService := ServiceResponse{Name: service.Name, Status: service.Status, Endpoints: make([]EndpointResponse, 0, len(service.Endpoints))}
			for _, endpoint := range service.Endpoints {
				mappedService.Endpoints = append(mappedService.Endpoints, mapEndpointReadModel(endpoint))
			}
			mapped.Services = append(mapped.Services, mappedService)
		}
		response.Environments = append(response.Environments, mapped)
	}
	return response, nil
}

func (service *OperationService) Endpoint(ctx context.Context, environmentID, endpointName string) (EndpointResponse, error) {
	endpoint, err := service.store.EndpointReadModel(ctx, domain.ID(environmentID), endpointName)
	if errors.Is(err, sql.ErrNoRows) {
		return EndpointResponse{}, domain.WrapProblem(err, domain.ErrorCodeNotFound, "The endpoint is not tracked.", endpointName, "Check the endpoint and environment names, then retry the command.", nil)
	}
	if err != nil {
		return EndpointResponse{}, err
	}
	return mapEndpointReadModel(endpoint), nil
}

func mapEndpointReadModel(endpoint state.EndpointReadModel) EndpointResponse {
	response := EndpointResponse{
		Name: endpoint.Name, Service: endpoint.Service, Kind: endpoint.Kind, Status: endpoint.Status,
		Host: endpoint.Host, Port: endpoint.Port, Scheme: endpoint.Scheme,
	}
	if endpoint.Status == domain.EndpointStatusUnavailable {
		response.Problem = domain.NewProblem(endpoint.ReasonCode, logging.Redact(endpoint.ReasonMessage), endpoint.Host, "Retry codock up after fixing the endpoint blocker.", nil)
	}
	return response
}

func invalidQueryProblem() *domain.Problem {
	return domain.NewProblem(domain.ErrorCodeInvalidArgument, "The environment query is invalid.", "query", "Use exact lowercase project, environment, and endpoint slugs.", nil)
}

func (client *Client) ListEnvironments(ctx context.Context, project, environment string) (EnvironmentListResponse, error) {
	values := make(url.Values)
	if project != "" {
		values.Set("project", project)
	}
	if environment != "" {
		values.Set("environment", environment)
	}
	path := "/environments"
	if encoded := values.Encode(); encoded != "" {
		path += "?" + encoded
	}
	var listed EnvironmentListResponse
	if err := client.Do(ctx, http.MethodGet, path, nil, &listed); err != nil {
		return EnvironmentListResponse{}, err
	}
	return listed, nil
}

func (client *Client) Endpoint(ctx context.Context, environmentID, endpointName string) (EndpointResponse, error) {
	if strings.TrimSpace(environmentID) == "" || strings.Contains(environmentID, "/") || !environmentNamePattern.MatchString(endpointName) {
		return EndpointResponse{}, errors.New("environment ID or endpoint name is invalid")
	}
	var endpoint EndpointResponse
	path := "/environments/" + url.PathEscape(environmentID) + "/endpoints/" + url.PathEscape(endpointName)
	if err := client.Do(ctx, http.MethodGet, path, nil, &endpoint); err != nil {
		return EndpointResponse{}, err
	}
	return endpoint, nil
}
