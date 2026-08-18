package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
)

var endpointSchemePattern = regexp.MustCompile(`^[a-z][a-z0-9+.-]*$`)

type endpointOutput struct {
	Name    string                `json:"name"`
	Service string                `json:"service"`
	Kind    domain.EndpointKind   `json:"kind"`
	Status  domain.EndpointStatus `json:"status"`
	Host    string                `json:"host"`
	Port    int                   `json:"port"`
	Scheme  string                `json:"scheme,omitempty"`
}

func renderEndpoint(writer io.Writer, endpoint daemon.EndpointResponse, format string) error {
	if err := validateStableEndpoint(endpoint); err != nil {
		return err
	}
	address := net.JoinHostPort(endpoint.Host, strconv.Itoa(endpoint.Port))
	switch format {
	case "address":
		_, err := fmt.Fprintln(writer, address)
		return err
	case "url":
		value, err := endpointURL(endpoint)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(writer, value)
		return err
	case "json":
		if endpoint.Scheme != "" && !endpointSchemePattern.MatchString(endpoint.Scheme) {
			return errors.New("endpoint scheme is invalid")
		}
		return json.NewEncoder(writer).Encode(endpointOutput{
			Name: endpoint.Name, Service: endpoint.Service, Kind: endpoint.Kind, Status: endpoint.Status,
			Host: endpoint.Host, Port: endpoint.Port, Scheme: endpoint.Scheme,
		})
	case "env":
		name := "CODOCK_" + strings.ToUpper(strings.ReplaceAll(endpoint.Name, "-", "_"))
		var output strings.Builder
		_, _ = fmt.Fprintf(&output, "%s_HOST=%s\n%s_PORT=%d\n", name, endpoint.Host, name, endpoint.Port)
		if endpoint.Scheme != "" {
			value, err := endpointURL(endpoint)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(&output, "%s_URL=%s\n", name, value)
		}
		_, err := io.WriteString(writer, output.String())
		return err
	default:
		return errors.New("endpoint format is invalid")
	}
}

func endpointURL(endpoint daemon.EndpointResponse) (string, error) {
	if endpoint.Scheme == "" {
		return "", errors.New("URL output requires a scheme; use --format address or add a scheme to the endpoint")
	}
	if !endpointSchemePattern.MatchString(endpoint.Scheme) {
		return "", errors.New("endpoint scheme is invalid; use --format address or configure a valid scheme")
	}
	host := net.JoinHostPort(endpoint.Host, strconv.Itoa(endpoint.Port))
	if endpoint.Kind == domain.EndpointKindHTTP && endpoint.Scheme == "http" && endpoint.Port == 80 {
		host = endpoint.Host
	}
	return (&url.URL{Scheme: endpoint.Scheme, Host: host}).String(), nil
}

func validateStableEndpoint(endpoint daemon.EndpointResponse) error {
	if _, err := domain.ComposeProjectName(endpoint.Name, domain.DefaultEnvironmentName); err != nil {
		return errors.New("endpoint name is invalid")
	}
	if endpoint.Host == "" || strings.ContainsAny(endpoint.Host, "@/:\\ \t\r\n") || endpoint.Port < 1 || endpoint.Port > 65535 {
		return errors.New("endpoint address is invalid")
	}
	return nil
}
