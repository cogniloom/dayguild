package main

import (
	"strings"
	"testing"
)

func TestWindowsTask(t *testing.T) {
	for _, part := range []string{"-Verb RunAs", "$identity.User.Value -ne $sid", "-AtStartup", "-LogonType S4U", "-RunLevel Limited", "-Argument 'background'", "-ExecutionTimeLimit ([TimeSpan]::Zero)", "-MultipleInstances IgnoreNew", "Start-ScheduledTask", "Stop-ScheduledTask", "Unregister-ScheduledTask"} {
		if !strings.Contains(taskScript, part) {
			t.Errorf("missing %s", part)
		}
	}
}
