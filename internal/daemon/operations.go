package daemon

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

func (client *Client) SubmitUp(ctx context.Context, request UpRequest) (OperationAcceptedResponse, error) {
	var accepted OperationAcceptedResponse
	if err := client.Do(ctx, http.MethodPost, "/environments/up", request, &accepted); err != nil {
		return OperationAcceptedResponse{}, err
	}
	return accepted, nil
}

func (client *Client) SubmitDown(ctx context.Context, request DownRequest) (OperationAcceptedResponse, error) {
	var accepted OperationAcceptedResponse
	if err := client.Do(ctx, http.MethodPost, "/environments/down", request, &accepted); err != nil {
		return OperationAcceptedResponse{}, err
	}
	return accepted, nil
}

func (client *Client) PreviewSetup(ctx context.Context) (SetupPreviewResponse, error) {
	var preview SetupPreviewResponse
	if err := client.Do(ctx, http.MethodGet, "/setup/preview", nil, &preview); err != nil {
		return SetupPreviewResponse{}, err
	}
	return preview, nil
}

func (client *Client) SubmitSetup(ctx context.Context, request SetupRequest) (OperationAcceptedResponse, error) {
	var accepted OperationAcceptedResponse
	if err := client.Do(ctx, http.MethodPost, "/setup", request, &accepted); err != nil {
		return OperationAcceptedResponse{}, err
	}
	return accepted, nil
}

func (client *Client) SubmitUninstall(ctx context.Context, request UninstallRequest) (OperationAcceptedResponse, error) {
	var accepted OperationAcceptedResponse
	if err := client.Do(ctx, http.MethodPost, "/uninstall", request, &accepted); err != nil {
		return OperationAcceptedResponse{}, err
	}
	return accepted, nil
}

func (client *Client) FinalizeUninstall(ctx context.Context) error {
	return client.Do(ctx, http.MethodPost, "/uninstall/finalize", nil, nil)
}

func (client *Client) Operation(ctx context.Context, operationID string) (OperationResponse, error) {
	if strings.TrimSpace(operationID) == "" || strings.Contains(operationID, "/") {
		return OperationResponse{}, errors.New("operation ID is invalid")
	}
	var operation OperationResponse
	if err := client.Do(ctx, http.MethodGet, "/operations/"+url.PathEscape(operationID), nil, &operation); err != nil {
		return OperationResponse{}, err
	}
	return operation, nil
}
