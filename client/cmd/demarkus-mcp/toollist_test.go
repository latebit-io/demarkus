package main

import (
	"testing"

	"github.com/latebit-io/demarkus/client/mcpfmt/mcpfmttest"
)

func TestAgentSurfaceGolden(t *testing.T) {
	for name, host := range map[string]string{"host": exampleHost, "nohost": ""} {
		t.Run(name, func(t *testing.T) {
			mcpfmttest.ToolsGolden(t, "testdata/tools-"+name+".json", toolSchemas(host))
			mcpfmttest.Golden(t, "testdata/instructions-"+name+".txt", []byte(serverInstructions(host)+"\n"))
			mcpfmttest.ServedToolsOnly(t, serverInstructions(host), toolSchemas(host))
		})
	}
}
