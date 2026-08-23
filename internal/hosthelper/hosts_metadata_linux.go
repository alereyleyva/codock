package hosthelper

import (
	"fmt"
	"os/exec"
	"strings"
)

func cloneHostsFile(source, destination string) error {
	output, err := exec.Command("/bin/cp", "--preserve=all", "--no-dereference", source, destination).CombinedOutput()
	if err != nil {
		return fmt.Errorf("clone hosts metadata: %w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}
