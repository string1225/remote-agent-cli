package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/string1225/remote-agent-cli/internal/gitauth"
)

func gitAuthReminder(output io.Writer, goos, config string, noStart bool) {
	if goos != "windows" {
		return
	}
	quoted := "'" + strings.ReplaceAll(config, "'", "''") + "'"
	fmt.Fprintln(output, tr("GitHub authorization for background tasks: desktop Git credentials are not shared with the Windows service."))
	fmt.Fprintln(output, tr("After configuring and starting the Windows service, authorize GitHub before using private repositories or pushing:"))
	if noStart {
		fmt.Fprintln(output, tr("If the service is disabled, start it from an administrator terminal first:"))
		fmt.Fprintf(output, "  remote-agent start --config %s\n", quoted)
	}
	fmt.Fprintln(output, "  "+gitauth.DeviceLoginCommand)
	fmt.Fprintln(output, "  gh auth status --hostname github.com")
}
