package compose

import (
	"fmt"
	"sort"
	"strings"

	"github.com/alereyleyva/codock/internal/domain"
)

func invalidComposeProblem(message, resource, remediation string, details map[string]any) error {
	return domain.WrapProblem(ErrInvalidModel, domain.ErrorCodeInvalidArgument, message, resource, remediation, details)
}

func missingServiceProblem(endpoint EndpointRequirement, services map[string]any) error {
	available := sortedKeys(services)
	details := map[string]any{"available_services": available}
	remediation := "Set the endpoint service to one of: " + strings.Join(available, ", ") + "."
	if suggestion := closestMatch(endpoint.Service, available); suggestion != "" {
		details["suggestion"] = suggestion
		remediation = fmt.Sprintf("Did you mean %q? Set endpoints.%s.service to %q.", suggestion, endpoint.Name, suggestion)
	}
	return domain.WrapProblem(
		ErrInvalidModel,
		domain.ErrorCodeComposeServiceMissing,
		fmt.Sprintf("Endpoint %q references missing Compose service %q.", endpoint.Name, endpoint.Service),
		"endpoints."+endpoint.Name+".service",
		remediation,
		details,
	)
}

func closestMatch(value string, candidates []string) string {
	best := ""
	bestDistance := len(value) + 1
	for _, candidate := range candidates {
		distance := editDistance(value, candidate)
		if distance < bestDistance {
			best = candidate
			bestDistance = distance
		}
	}
	limit := 2
	if len(value)/3 > limit {
		limit = len(value) / 3
	}
	if bestDistance > limit {
		return ""
	}
	return best
}

func editDistance(left, right string) int {
	previous := make([]int, len(right)+1)
	for index := range previous {
		previous[index] = index
	}
	for leftIndex, leftCharacter := range left {
		current := make([]int, len(right)+1)
		current[0] = leftIndex + 1
		for rightIndex, rightCharacter := range right {
			cost := 0
			if leftCharacter != rightCharacter {
				cost = 1
			}
			current[rightIndex+1] = min(current[rightIndex]+1, previous[rightIndex+1]+1, previous[rightIndex]+cost)
		}
		previous = current
	}
	return previous[len(right)]
}

func exposedTargets(service map[string]any) []string {
	targets := make(map[string]struct{})
	ports, _ := service["ports"].([]any)
	for _, rawPort := range ports {
		port, _ := rawPort.(map[string]any)
		if target, ok := integerValue(port["target"]); ok {
			targets[fmt.Sprintf("%d", target)] = struct{}{}
		}
	}
	exposed, _ := service["expose"].([]any)
	for _, rawPort := range exposed {
		value, _, _ := strings.Cut(fmt.Sprint(rawPort), "/")
		targets[value] = struct{}{}
	}
	values := make([]string, 0, len(targets))
	for value := range targets {
		values = append(values, value)
	}
	sort.Strings(values)
	return values
}
